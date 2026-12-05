//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
)

// TestDataTasksThroughAsynq runs imports and exports through the real queue:
// the API enqueues on Redis, an Asynq server dequeues from the bulk queue
// and runs the handlers registered exactly as cmd/worker registers them.
func TestDataTasksThroughAsynq(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	redisOpt, err := jobs.RedisOpt(env.redisURL)
	if err != nil {
		t.Fatal(err)
	}
	client := asynq.NewClient(redisOpt)
	t.Cleanup(func() { _ = client.Close() })
	a.data.SetQueue(dataio.QueueFrom(jobs.AsynqEnqueuer{Client: client}))

	srv := asynq.NewServer(redisOpt, asynq.Config{Concurrency: 2, Queues: map[string]int{jobs.QueueBulk: 1},
		LogLevel: asynq.ErrorLevel})
	mux := asynq.NewServeMux()
	a.data.Register(mux, discardLogger())
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)

	o := a.signUp(t, uniqueEmail("q"), "Queue Co")
	tok := call{token: o.AccessToken}
	catalogBasics(t, a, o.AccessToken)

	waitFor := func(path string, done func(status string) bool, v any) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			var s struct {
				Status string `json:"status"`
			}
			r := a.do(t, "GET", path, nil, tok).must(t, 200)
			r.into(t, &s)
			if done(s.Status) {
				r.into(t, v)
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s still %s", path, s.Status)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	f := uploadFile(t, a, tok, "import", "q.csv", "text/csv", []byte("SKU,Name,Unit,Standard price\nQ-1,Queued item,pcs,10\nQ-2,Other,pcs,x\n"))
	var j importJobDTO
	a.do(t, "POST", "/imports", map[string]any{"kind": "products", "file_id": f.ID}, tok).must(t, 202).into(t, &j)
	waitFor("/imports/"+j.ID, func(s string) bool { return s != "queued" && s != "validating" }, &j)
	expectCounts(t, j, "validated total=2 errors=1 create=1 update=0 committed=0 skipped=0 failed=0")

	a.do(t, "POST", "/imports/"+j.ID+"/commit", map[string]any{"mode": "skip_duplicates"}, tok).must(t, 202)
	waitFor("/imports/"+j.ID, func(s string) bool { return s == "completed" || s == "failed" }, &j)
	expectCounts(t, j, "completed total=2 errors=1 create=1 update=0 committed=1 skipped=0 failed=0")
	lookupVariant(t, a, tok, "Q-1")

	var e exportJobDTO
	a.do(t, "POST", "/exports", map[string]any{"kind": "products", "format": "xlsx"}, tok).must(t, 202).into(t, &e)
	waitFor("/exports/"+e.ID, func(s string) bool { return s == "completed" || s == "failed" }, &e)
	if e.Status != "completed" || *e.RowCount != 1 || e.Download == nil {
		t.Fatalf("export %+v", e)
	}
	download(t, a, e.Download.URL)

	// A task that exhausted its retries leaves the job failed, not stuck.
	var e2 exportJobDTO
	a.data.SetQueue(noopQueue{})
	a.do(t, "POST", "/exports", map[string]any{"kind": "customers"}, tok).must(t, 202).into(t, &e2)
	if err := a.data.Abandon(context.Background(), dataio.TaskExportRun,
		dataio.Task{TenantID: o.Tenant.ID, UserID: o.User.ID, JobID: uuid.MustParse(e2.ID)}); err != nil {
		t.Fatal(err)
	}
	a.do(t, "GET", "/exports/"+e2.ID, nil, tok).must(t, 200).into(t, &e2)
	if e2.Status != "failed" || e2.Error == nil {
		t.Fatalf("abandoned export %+v", e2)
	}
}

type noopQueue struct{}

func (noopQueue) Enqueue(context.Context, string, dataio.Task) error { return nil }
