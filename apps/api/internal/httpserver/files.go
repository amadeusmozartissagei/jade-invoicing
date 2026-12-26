package httpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Files of issued documents (ADR 0017, ADR 0020): issuing asks for them, the
// drain endpoint makes them, and GET /files hands out presigned download URLs.

// downloadTTL is how long a presigned URL works (ADR 0017, P5).
const downloadTTL = 5 * time.Minute

// Drain settings (ADR 0017, P2 and D4): a failed render is tried again a
// minute later. A drain starts no message after 15 seconds and gives one
// message at most 8, so it answers within 23 seconds: below the server's
// 30-second write timeout and pg_net's 25 seconds.
const (
	drainVisibility = 60 * time.Second
	drainBudget     = 15 * time.Second
	drainPerMessage = 8 * time.Second
)

const fileAttempts = 5

// requestFile asks for one file of the document, in the issue transaction, so
// a failed issue asks for nothing (ADR 0017, D1). The job is what GET /files
// shows until the file exists (ADR 0019).
func requestFile(ctx context.Context, kind string, id uuid.UUID) error {
	if err := queries(ctx).InsertInvoiceFileJob(ctx, store.InsertInvoiceFileJobParams{InvoiceID: id, Kind: kind}); err != nil {
		return fmt.Errorf("insert file job: %w", err)
	}
	t := tenantFrom(ctx)
	return worker.Enqueue(ctx, t.tx, kind, t.tenant.ID, id)
}

func (h *handlers) ListInvoiceFiles(ctx context.Context, req api.ListInvoiceFilesRequestObject) (api.ListInvoiceFilesResponseObject, error) {
	q := queries(ctx)
	if _, err := q.GetInvoice(ctx, req.Id); errors.Is(err, pgx.ErrNoRows) {
		return api.ListInvoiceFiles404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: invoiceNotFound(ctx)},
		}, nil
	} else if err != nil {
		return nil, fmt.Errorf("read invoice: %w", err)
	}
	statuses, err := q.ListInvoiceFileStatuses(ctx, req.Id)
	if err != nil {
		return nil, fmt.Errorf("list file statuses: %w", err)
	}
	rows, err := q.ListInvoiceFiles(ctx, []string{req.Id.String()})
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	out := api.ListInvoiceFiles200JSONResponse{}
	out.Body.Statuses = make([]api.InvoiceFileState, 0, len(statuses))
	for _, s := range statuses {
		out.Body.Statuses = append(out.Body.Statuses, api.InvoiceFileState{
			Kind: api.InvoiceFileKind(s.Kind), Status: api.InvoiceFileStatus(s.Status),
		})
	}
	if out.Body.Data, err = h.fileBodies(ctx, rows); err != nil {
		return nil, err
	}
	return out, nil
}

var errStorageNotConfigured = errors.New("storage not configured: JADE_S3_* is not set")

// fileBodies adds a download URL to each file.
func (h *handlers) fileBodies(ctx context.Context, rows []store.AppInvoiceFile) ([]api.InvoiceFile, error) {
	out := make([]api.InvoiceFile, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	if h.files == nil {
		return nil, errStorageNotConfigured
	}
	expires := time.Now().Add(downloadTTL).UTC().Truncate(time.Second)
	for _, f := range rows {
		u, err := h.files.PresignGet(ctx, f.StoragePath, downloadTTL)
		if err != nil {
			return nil, err
		}
		out = append(out, api.InvoiceFile{
			Kind: api.InvoiceFileKind(f.Kind), ContentType: f.ContentType, ByteSize: f.ByteSize,
			Sha256: hex.EncodeToString(f.Sha256), GeneratorCheckedWith: f.GeneratorCheckedWith,
			Url: u, UrlExpiresAt: expires,
		})
	}
	return out, nil
}

// drainHandler is POST /internal/queue/drain, which pg_cron calls through
// pg_net (ADR 0017, P7 and D4). It is not part of the public contract.
func drainHandler(cfg Config) http.Handler {
	log, pool, token := cfg.Logger, cfg.DB, cfg.DrainToken
	want := sha256.Sum256([]byte(token))
	// A queue whose handler cannot work is not read at all, so its messages
	// wait without using up attempts (ADR 0017, D10).
	var queues []worker.Queue
	// The queues are drained at the same time, so their order means nothing.
	if cfg.Files != nil {
		queues = append(queues, worker.Queue{
			Name: worker.XRechnungQueue, Handle: worker.WriteXRechnung(pool, log, cfg.Files),
			GivenUp: worker.FileGivenUp(pool, worker.KindXRechnung), MaxAttempts: fileAttempts, Visibility: drainVisibility,
		})
	}
	if cfg.Renderer != nil && cfg.Files != nil {
		queues = append(queues, worker.Queue{
			Name: worker.RenderQueue, Handle: worker.RenderPDF(pool, log, cfg.Renderer, cfg.Files),
			GivenUp: worker.FileGivenUp(pool, worker.KindPDF), MaxAttempts: fileAttempts, Visibility: drainVisibility,
		})
	}
	if cfg.WebhookKeys != nil {
		queues = append(queues, deliveryQueue(cfg))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id := RequestID(req.Context())
		if !drainAuthorized(req.Header.Get("Authorization"), token, want) {
			unauthorized(w, id)
			return
		}
		if pool == nil {
			log.Error("drain", "request_id", id, "error", errDBNotConfigured)
			problem.Write(w, problem.New(problem.Internal, id, ""))
			return
		}
		d := worker.Drainer{Pool: pool, Log: log, Budget: drainBudget, MessageTimeout: drainPerMessage, Queues: queues}
		report, err := d.Drain(req.Context())
		if err != nil {
			log.Error("drain", "request_id", id, "error", err)
			problem.Write(w, problem.New(problem.Internal, id, ""))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"queues": report})
	})
}

// drainAuthorized compares hashes in constant time, so neither the token's
// content nor its length leaks through timing. An unset token admits no one.
func drainAuthorized(header, token string, want [32]byte) bool {
	if token == "" {
		return false
	}
	scheme, got, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	sum := sha256.Sum256([]byte(got))
	return subtle.ConstantTimeCompare(sum[:], want[:]) == 1
}
