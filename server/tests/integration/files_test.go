//go:build integration

package integration

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fileDTO struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Status      string `json:"status"`
	Width       *int   `json:"width"`
	Height      *int   `json:"height"`
}

type uploadDTO struct {
	File    fileDTO           `json:"file"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

type linkDTO struct {
	URL string `json:"url"`
}

// raw sends a request to an absolute API path (signed URLs), without a session.
func (a *app) raw(t *testing.T, method, path, contentType string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func requestUpload(t *testing.T, a *app, tok call, kind, name, ct string, size int) uploadDTO {
	t.Helper()
	var up uploadDTO
	a.do(t, "POST", "/files/upload-url", map[string]any{"kind": kind, "filename": name, "content_type": ct, "size_bytes": size}, tok).
		must(t, 201).into(t, &up)
	return up
}

// uploadFile runs the whole client flow: upload URL → PUT → confirm.
func uploadFile(t *testing.T, a *app, tok call, kind, name, ct string, data []byte) fileDTO {
	t.Helper()
	up := requestUpload(t, a, tok, kind, name, ct, len(data))
	if res, b := a.raw(t, up.Method, up.URL, up.Headers["Content-Type"], data); res.StatusCode != 204 {
		t.Fatalf("PUT: %d %s", res.StatusCode, b)
	}
	var f fileDTO
	a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).must(t, 200).into(t, &f)
	return f
}

func download(t *testing.T, a *app, url string) (*http.Response, []byte) {
	t.Helper()
	res, b := a.raw(t, "GET", url, "", nil)
	if res.StatusCode != 200 {
		t.Fatalf("download: %d %s", res.StatusCode, b)
	}
	return res, b
}

func testPNG(t *testing.T, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// jpegWithGPS inserts an EXIF (APP1) segment carrying a fake location.
func jpegWithGPS(t *testing.T) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 6)), nil); err != nil {
		t.Fatal(err)
	}
	payload := []byte("Exif\x00\x00GPS-LAT-18.5204-LON-73.8567")
	seg := append([]byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}, payload...)
	src := b.Bytes()
	return append(append(append([]byte{}, src[:2]...), seg...), src[2:]...)
}

func TestFiles(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("files"), "Files Co")
	tok := call{token: o.AccessToken}

	t.Run("upload URL validation and permission", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"kind": "avatar", "filename": "a.png", "content_type": "image/png", "size_bytes": 10},
			{"kind": "product_image", "filename": "a.gif", "content_type": "image/gif", "size_bytes": 10},
			{"kind": "product_image", "filename": "a.png", "content_type": "image/png", "size_bytes": 6 << 20},
			{"kind": "import", "filename": "", "content_type": "text/csv", "size_bytes": 10},
			{"kind": "import", "filename": "x.csv", "content_type": "text/csv", "size_bytes": 0},
		} {
			a.do(t, "POST", "/files/upload-url", body, tok).code(t, 422, "VALIDATION_FAILED")
		}
		cashier := call{token: staffToken(t, a, o, "cashier")}
		a.do(t, "POST", "/files/upload-url", map[string]any{"kind": "product_image", "filename": "a.png",
			"content_type": "image/png", "size_bytes": 10}, cashier).code(t, 403, "FORBIDDEN")
		// Cashiers create customers, so they may upload a customer import.
		requestUpload(t, a, cashier, "import", "c.csv", "text/csv", 10)
	})

	t.Run("signed PUT enforces type, size and signature", func(t *testing.T) {
		data := []byte("sku,name\nA,B\n")
		up := requestUpload(t, a, tok, "import", "../../etc/p.csv", "text/csv", len(data))
		if up.File.Filename != "p.csv" || up.File.Status != "pending" || !strings.HasPrefix(up.URL, "/api/v1/files/content/") {
			t.Fatalf("%+v", up)
		}
		// Not uploaded yet.
		a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).code(t, 422, "FILE_NOT_UPLOADED")
		if res, _ := a.raw(t, "PUT", up.URL, "text/plain", data); res.StatusCode != 422 {
			t.Fatalf("wrong type: %d", res.StatusCode)
		}
		if res, _ := a.raw(t, "PUT", up.URL, "text/csv", append(data, 'x')); res.StatusCode != 422 {
			t.Fatalf("wrong size: %d", res.StatusCode)
		}
		tampered := up.URL[:len(up.URL)-3] + "AAA"
		if res, b := a.raw(t, "PUT", tampered, "text/csv", data); res.StatusCode != 403 || !strings.Contains(string(b), "LINK_INVALID") {
			t.Fatalf("tampered: %d %s", res.StatusCode, b)
		}
		// The token is the capability: a download token can't upload.
		if res, _ := a.raw(t, "PUT", up.URL, "text/csv", data); res.StatusCode != 204 {
			t.Fatalf("upload: %d", res.StatusCode)
		}
		var f fileDTO
		a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).must(t, 200).into(t, &f)
		if f.Status != "ready" || f.ContentType != "text/csv" {
			t.Fatalf("%+v", f)
		}
		a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).must(t, 200) // idempotent
		var l linkDTO
		a.do(t, "GET", "/files/"+f.ID+"/download-url", nil, tok).must(t, 200).into(t, &l)
		if res, _ := a.raw(t, "PUT", l.URL, "text/csv", data); res.StatusCode != 403 {
			t.Fatalf("download link accepted an upload: %d", res.StatusCode)
		}
		res, b := download(t, a, l.URL)
		if !bytes.Equal(b, data) || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("download: %q %v", b, res.Header)
		}
		// Import files are private to the uploader, and invisible to other tenants.
		manager := call{token: staffToken(t, a, o, "manager")}
		a.do(t, "GET", "/files/"+f.ID+"/download-url", nil, manager).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/files/"+f.ID+"/confirm", nil, manager).code(t, 404, "RESOURCE_NOT_FOUND")
		other := a.signUp(t, uniqueEmail("files-b"), "Other Co")
		a.do(t, "GET", "/files/"+f.ID+"/download-url", nil, call{token: other.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("content is sniffed, not trusted", func(t *testing.T) {
		fake := []byte("this is not an image at all")
		up := requestUpload(t, a, tok, "product_image", "x.png", "image/png", len(fake))
		a.raw(t, "PUT", up.URL, "image/png", fake)
		a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).code(t, 422, "FILE_INVALID")

		bin := []byte{0xD0, 0xCF, 0x11, 0xE0, 1, 2, 3, 4}
		up = requestUpload(t, a, tok, "import", "old.xls", "application/vnd.ms-excel", len(bin))
		a.raw(t, "PUT", up.URL, "application/vnd.ms-excel", bin)
		r := a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok)
		r.code(t, 422, "FILE_INVALID")

		huge := testPNG(t, 9000, 1) // small file, too many pixels per side
		up = requestUpload(t, a, tok, "product_image", "wide.png", "image/png", len(huge))
		a.raw(t, "PUT", up.URL, "image/png", huge)
		a.do(t, "POST", "/files/"+up.File.ID+"/confirm", nil, tok).code(t, 422, "FILE_INVALID")
	})

	t.Run("images are re-encoded without metadata", func(t *testing.T) {
		src := jpegWithGPS(t)
		f := uploadFile(t, a, tok, "product_image", "shop.jpg", "image/jpeg", src)
		if f.ContentType != "image/jpeg" || f.Width == nil || *f.Width != 8 || *f.Height != 6 {
			t.Fatalf("%+v", f)
		}
		var l linkDTO
		a.do(t, "GET", "/files/"+f.ID+"/download-url", nil, tok).must(t, 200).into(t, &l)
		res, b := download(t, a, l.URL)
		if bytes.Contains(b, []byte("GPS-LAT")) || int64(len(b)) != f.SizeBytes {
			t.Fatal("EXIF survived re-encoding")
		}
		if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
		if res.Header.Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline") {
			t.Fatalf("headers %v", res.Header)
		}
		// Any user who can view products may view product images.
		cashier := call{token: staffToken(t, a, o, "cashier")}
		a.do(t, "GET", "/files/"+f.ID+"/download-url", nil, cashier).must(t, 200)
	})
}

type imageDTO struct {
	ID       string  `json:"id"`
	FileID   string  `json:"file_id"`
	Position int     `json:"position"`
	URL      *string `json:"url"`
}

func TestProductImages(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("img"), "Image Co")
	tok := call{token: o.AccessToken}
	unit, _ := catalogBasics(t, a, o.AccessToken)
	var p productDTO
	a.do(t, "POST", "/products", map[string]any{"name": "Kaju Katli", "unit_id": unit.ID,
		"variants": []map[string]any{{"sku": "KK-1", "standard_price": "900"}}}, tok).must(t, 201).into(t, &p)
	img := func() fileDTO { return uploadFile(t, a, tok, "product_image", "k.png", "image/png", testPNG(t, 4, 4)) }
	f1, f2, f3 := img(), img(), img()

	var imgs []imageDTO
	for _, f := range []fileDTO{f1, f2, f3} {
		a.do(t, "POST", "/products/"+p.ID+"/images", map[string]any{"file_id": f.ID}, tok).must(t, 201).into(t, &imgs)
	}
	if len(imgs) != 3 || imgs[0].FileID != f1.ID || imgs[2].Position != 2 || imgs[0].URL == nil {
		t.Fatalf("%+v", imgs)
	}
	download(t, a, *imgs[0].URL)

	a.do(t, "POST", "/products/"+p.ID+"/images", map[string]any{"file_id": f1.ID}, tok).code(t, 422, "VALIDATION_FAILED")
	csv := uploadFile(t, a, tok, "import", "x.csv", "text/csv", []byte("a\n1\n"))
	a.do(t, "POST", "/products/"+p.ID+"/images", map[string]any{"file_id": csv.ID}, tok).code(t, 422, "VALIDATION_FAILED")
	pending := requestUpload(t, a, tok, "product_image", "p.png", "image/png", 10)
	a.do(t, "POST", "/products/"+p.ID+"/images", map[string]any{"file_id": pending.File.ID}, tok).code(t, 422, "FILE_NOT_READY")

	// Reorder: the first becomes primary; every image exactly once.
	a.do(t, "PUT", "/products/"+p.ID+"/images/order", map[string]any{"image_ids": []string{imgs[2].ID, imgs[0].ID}}, tok).
		code(t, 422, "VALIDATION_FAILED")
	a.do(t, "PUT", "/products/"+p.ID+"/images/order", map[string]any{"image_ids": []string{imgs[2].ID, imgs[0].ID, imgs[1].ID}}, tok).
		must(t, 200).into(t, &imgs)
	if imgs[0].FileID != f3.ID || imgs[1].FileID != f1.ID {
		t.Fatalf("order %+v", imgs)
	}

	var list []struct {
		ID           string `json:"id"`
		PrimaryImage *struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		} `json:"primary_image"`
	}
	a.do(t, "GET", "/products", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 1 || list[0].PrimaryImage == nil || list[0].PrimaryImage.ID != imgs[0].ID {
		t.Fatalf("list %+v", list)
	}

	a.do(t, "DELETE", "/products/"+p.ID+"/images/"+imgs[0].ID, nil, tok).must(t, 200).into(t, &imgs)
	if len(imgs) != 2 || imgs[0].FileID != f1.ID || imgs[0].Position != 0 || imgs[1].Position != 1 {
		t.Fatalf("after delete %+v", imgs)
	}

	cashier := call{token: staffToken(t, a, o, "cashier")}
	a.do(t, "GET", "/products/"+p.ID+"/images", nil, cashier).must(t, 200)
	a.do(t, "DELETE", "/products/"+p.ID+"/images/"+imgs[0].ID, nil, cashier).code(t, 403, "FORBIDDEN")
	other := a.signUp(t, uniqueEmail("img-b"), "Other Co")
	a.do(t, "GET", "/products/"+p.ID+"/images", nil, call{token: other.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
}

type rawResp struct {
	status int
	header http.Header
	body   []byte
}

// rawAuth sends an authenticated request and returns the raw body (file
// downloads such as templates).
func (a *app) rawAuth(t *testing.T, method, path, token string) rawResp {
	t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return rawResp{status: res.StatusCode, header: res.Header, body: b}
}
