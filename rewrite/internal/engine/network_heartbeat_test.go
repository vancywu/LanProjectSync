package engine

import (
	"context"
	"testing"
	"time"
)

func TestStatusRefreshesActiveJobHeartbeat(t *testing.T) {
	_, _, _, service, _ := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := &Job{ID: ID(), State: "transferring", Ctx: ctx, Cancel: cancel, Touched: time.Now().Add(-9 * time.Minute)}
	service.Mu.Lock()
	service.Jobs[job.ID] = job
	service.Mu.Unlock()

	if _, err := service.Status(job.ID); err != nil {
		t.Fatal(err)
	}
	service.Mu.Lock()
	touched := job.Touched
	service.Mu.Unlock()
	if time.Since(touched) > time.Second {
		t.Fatalf("status poll did not refresh job heartbeat: age=%v", time.Since(touched))
	}
}
