package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

type sample struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func decode(body, contentType string) error {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	var s sample
	return DecodeJSON(r, &s)
}

func fields(t *testing.T, err error) map[string]any {
	t.Helper()
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "VALIDATION_FAILED" {
		t.Fatalf("want VALIDATION_FAILED, got %v", err)
	}
	f, _ := ae.Details["fields"].(map[string]any)
	return f
}

func TestDecodeJSON(t *testing.T) {
	if err := decode(`{"name":"a","age":3}`, "application/json; charset=utf-8"); err != nil {
		t.Fatalf("valid body rejected: %v", err)
	}
	if f := fields(t, decode(`{"name":"a","admin":true}`, "")); f["admin"] == nil {
		t.Errorf("unknown field not reported: %v", f)
	}
	if f := fields(t, decode(`{"age":"x"}`, "")); f["age"] == nil {
		t.Errorf("type error not reported: %v", f)
	}
	for _, bad := range []string{``, `{`, `{"name":"a"} {"name":"b"}`, `[]`} {
		if err := decode(bad, ""); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := decode(`{}`, "text/plain"); err == nil {
		t.Error("wrong content type accepted")
	}
}

func TestOptional(t *testing.T) {
	var v struct {
		A Optional[string] `json:"a"`
		B Optional[string] `json:"b"`
		C Optional[int]    `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"a":null,"c":5}`), &v); err != nil {
		t.Fatal(err)
	}
	if !v.A.Set || !v.A.Null || v.A.Ptr() != nil {
		t.Errorf("a: %+v", v.A)
	}
	if v.B.Set {
		t.Errorf("b should be absent: %+v", v.B)
	}
	if !v.C.Set || v.C.Null || *v.C.Ptr() != 5 {
		t.Errorf("c: %+v", v.C)
	}
	if err := json.Unmarshal([]byte(`{"c":"x"}`), &v); err == nil {
		t.Error("type mismatch accepted")
	}
}

func TestFieldErrors(t *testing.T) {
	var f FieldErrors = FieldErrors{}
	if f.Err() != nil {
		t.Fatal("empty FieldErrors must be nil")
	}
	f.Add("email", "first")
	f.Add("email", "second")
	if got := fields(t, f.Err())["email"]; got != "first" {
		t.Errorf("first error must win, got %v", got)
	}
}
