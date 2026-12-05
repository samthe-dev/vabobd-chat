package media

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"vabobd.chat/backend/internal/s3"
	"vabobd.chat/backend/internal/store"
)

// Job kinds processed by the bounded worker pool (§8). The pool is small
// (default 2) and memory-limited by the container so it cannot starve the
// WebSocket server.
type Job struct {
	Kind         string // "process" or "delete-r2"
	AttachmentID uuid.UUID
}

type Worker struct {
	Store *store.Store
	S3    *s3.Client
	Jobs  chan Job
	Log   *slog.Logger
	quit  chan struct{}
}

func NewWorker(st *store.Store, s3c *s3.Client, log *slog.Logger, poolSize int) *Worker {
	w := &Worker{Store: st, S3: s3c, Jobs: make(chan Job, 128), Log: log, quit: make(chan struct{})}
	for i := 0; i < poolSize; i++ {
		go w.loop()
	}
	return w
}

func (w *Worker) Enqueue(j Job) {
	select {
	case w.Jobs <- j:
	default:
		w.Log.Warn("media job queue full, dropping job", "kind", j.Kind)
	}
}

func (w *Worker) Stop() { close(w.quit) }

func (w *Worker) loop() {
	for {
		select {
		case <-w.quit:
			return
		case j := <-w.Jobs:
			w.handle(context.Background(), j)
		}
	}
}

func (w *Worker) handle(ctx context.Context, j Job) {
	switch j.Kind {
	case "process":
		w.process(ctx, j.AttachmentID)
	case "delete-r2":
		w.deleteR2(ctx, j.AttachmentID)
	}
}

func (w *Worker) process(ctx context.Context, id uuid.UUID) {
	a, err := w.Store.GetAttachment(ctx, id)
	if err != nil {
		w.Log.Error("media worker: attachment not found", "id", id.String(), "err", err)
		return
	}
	if a.StagingKey == nil {
		_ = w.Store.SetAttachmentStatus(ctx, id, "failed")
		return
	}
	raw, err := w.S3.Get(ctx, *a.StagingKey)
	if err != nil {
		w.Log.Error("media worker: r2 fetch failed", "id", id.String(), "err", err)
		_ = w.Store.SetAttachmentStatus(ctx, id, "failed")
		return
	}
	if int64(len(raw)) != derefInt64(a.SizeBytes) {
		// Re-check real size (§8): the declared size was only a claim.
		w.Log.Warn("media worker: real size differs from declared size", "id", id.String())
	}
	res, err := Process(raw, derefStr(a.Mime))
	if err != nil {
		w.Log.Warn("media worker: processing failed", "id", id.String(), "err", err)
		_ = w.Store.SetAttachmentStatus(ctx, id, "failed")
		return
	}
	ext := "webp"
	if res.Format != "webp" {
		ext = res.Format // stdlib fallback: "jpeg"
	}
	imageKey := "img/" + id.String() + "." + ext
	thumbKey := "thumb/" + id.String() + "." + ext
	contentType := "image/" + res.Format
	if res.Format == "jpeg" {
		contentType = "image/jpeg"
	}
	if err := w.S3.Put(ctx, imageKey, contentType, res.Image); err != nil {
		w.Log.Error("media worker: r2 put image failed", "id", id.String(), "err", err)
		_ = w.Store.SetAttachmentStatus(ctx, id, "failed")
		return
	}
	if err := w.S3.Put(ctx, thumbKey, contentType, res.Thumb); err != nil {
		w.Log.Error("media worker: r2 put thumb failed", "id", id.String(), "err", err)
		_ = w.Store.SetAttachmentStatus(ctx, id, "failed")
		return
	}
	_ = w.S3.Delete(ctx, *a.StagingKey)
	if err := w.Store.SetAttachmentReady(ctx, id, imageKey, thumbKey, res.Width, res.Height, res.SizeBytes); err != nil {
		w.Log.Error("media worker: db ready failed", "id", id.String(), "err", err)
	}
}

func (w *Worker) deleteR2(ctx context.Context, id uuid.UUID) {
	a, err := w.Store.GetAttachment(ctx, id)
	if err != nil {
		return
	}
	if a.ImageKey != nil {
		_ = w.S3.Delete(ctx, *a.ImageKey)
	}
	if a.ThumbKey != nil {
		_ = w.S3.Delete(ctx, *a.ThumbKey)
	}
	_ = w.Store.MarkAttachmentDeleted(ctx, id)
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
