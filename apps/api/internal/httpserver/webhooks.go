package httpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/oapi-codegen/nullable"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Webhook endpoints and their deliveries (ADR 0009, ADR 0022). A signing
// secret leaves the API in one response, the one that creates it; everywhere
// else it is encrypted or absent.

// Delivery settings (ADR 0022, V5 and V6). An attempt may take the receiver's
// 15 seconds and 2 for the database. Most of that is waiting, so many run at
// once. Ten reads are the ten attempts; the others are for attempts that
// were cut off before they were recorded.
const (
	deliveryWorkers    = 16
	deliveryPerMessage = webhook.Timeout + 2*time.Second
	deliveryReads      = 25
)

// maxWebhookEndpoints is how many endpoints a tenant can have, disabled ones
// included, because none is ever deleted. Each event goes to every enabled
// endpoint, so this bounds what one tenant can send to one victim (ADR 0023).
const maxWebhookEndpoints = 5

// deliveryQueue is the drain's part for webhooks.
func deliveryQueue(cfg Config) worker.Queue {
	sender := cfg.Webhooks
	if sender == nil {
		sender = webhook.NewSender()
	}
	return worker.Queue{
		Name: worker.DeliveryQueue, Handle: worker.Deliver(cfg.DB, cfg.Logger, cfg.WebhookKeys, sender),
		GivenUp: worker.DeliveryGivenUp(cfg.DB), MaxAttempts: deliveryReads, Visibility: drainVisibility,
		Workers: deliveryWorkers, MessageTimeout: deliveryPerMessage,
	}
}

const (
	codeURLNotAllowed    = "url_not_allowed"
	auditWebhookEndpoint = "webhook_endpoint"
	auditWebhookDelivery = "webhook_delivery"
)

func (h *handlers) CreateWebhookEndpoint(ctx context.Context, req api.CreateWebhookEndpointRequestObject) (api.CreateWebhookEndpointResponseObject, error) {
	in := req.Body
	if errs := checkWebhookURL(&in.Url); len(errs) > 0 {
		return api.CreateWebhookEndpoint422ApplicationProblemPlusJSONResponse{
			UnprocessableContentApplicationProblemPlusJSONResponse: api.UnprocessableContentApplicationProblemPlusJSONResponse{
				Body: errs.problem(ctx, problem.ValidationFailed),
			},
		}, nil
	}
	if h.webhookKeys == nil {
		return api.CreateWebhookEndpoint503ApplicationProblemPlusJSONResponse{
			ServiceUnavailableApplicationProblemPlusJSONResponse: api.ServiceUnavailableApplicationProblemPlusJSONResponse{
				Body: h.webhooksUnavailable(ctx),
			},
		}, nil
	}
	q := queries(ctx)
	if err := q.LockTenant(ctx); err != nil {
		return nil, fmt.Errorf("lock tenant: %w", err)
	}
	if n, err := q.CountWebhookEndpoints(ctx); err != nil {
		return nil, fmt.Errorf("count webhook endpoints: %w", err)
	} else if n >= maxWebhookEndpoints {
		return api.CreateWebhookEndpoint409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.LimitReached, RequestID(ctx), fmt.Sprintf(
					"A tenant can have %d webhook endpoints, disabled ones included. Change one that is not used any more.", maxWebhookEndpoints)),
			},
		}, nil
	}
	id, secret := uuid.New(), webhook.NewSecret()
	sealed, keyID := h.webhookKeys.Seal(id, secret)
	e, err := q.InsertWebhookEndpoint(ctx, store.InsertWebhookEndpointParams{
		ID: id, Url: in.Url, EventTypes: eventTypes(in.EventTypes), Enabled: in.Enabled == nil || *in.Enabled,
		SecretCiphertext: sealed, SecretKeyID: keyID,
	})
	if err != nil {
		return nil, fmt.Errorf("create webhook endpoint: %w", err)
	}
	if err := audit(ctx, "webhook_endpoint.create", auditWebhookEndpoint, id, nil); err != nil {
		return nil, err
	}
	b := webhookEndpointBody(e)
	location := "/v1/webhook-endpoints/" + id.String()
	return api.CreateWebhookEndpoint201JSONResponse{
		Body: api.WebhookEndpointCreated{
			Id: b.Id, Url: b.Url, EventTypes: b.EventTypes, Enabled: b.Enabled, DisabledReason: b.DisabledReason,
			PreviousSecretExpiresAt: b.PreviousSecretExpiresAt, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
			Secret: nullable.NewNullableWithValue(webhook.FormatSecret(secret)),
		},
		Headers: api.CreateWebhookEndpoint201ResponseHeaders{Location: &location},
	}, nil
}

func (h *handlers) GetWebhookEndpoint(ctx context.Context, req api.GetWebhookEndpointRequestObject) (api.GetWebhookEndpointResponseObject, error) {
	e, err := queries(ctx).GetWebhookEndpoint(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.GetWebhookEndpoint404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: webhookEndpointNotFound(ctx)},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read webhook endpoint: %w", err)
	}
	return api.GetWebhookEndpoint200JSONResponse{Body: webhookEndpointBody(e)}, nil
}

// PatchWebhookEndpoint applies a JSON Merge Patch. The contract has already
// refused null, because no field can be cleared. As for customers, a patch
// that changes nothing writes nothing.
func (h *handlers) PatchWebhookEndpoint(ctx context.Context, req api.PatchWebhookEndpointRequestObject) (api.PatchWebhookEndpointResponseObject, error) {
	in := req.Body
	if errs := checkWebhookURL(in.Url); len(errs) > 0 {
		return api.PatchWebhookEndpoint422ApplicationProblemPlusJSONResponse{
			UnprocessableContentApplicationProblemPlusJSONResponse: api.UnprocessableContentApplicationProblemPlusJSONResponse{
				Body: errs.problem(ctx, problem.ValidationFailed),
			},
		}, nil
	}
	q := queries(ctx)
	e, err := q.GetWebhookEndpointForUpdate(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.PatchWebhookEndpoint404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: webhookEndpointNotFound(ctx)},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock webhook endpoint: %w", err)
	}

	var changed []string
	if in.Url != nil && *in.Url != e.Url {
		e.Url = *in.Url
		changed = append(changed, "url")
	}
	if types := eventTypes(in.EventTypes); in.EventTypes != nil && !slices.Equal(types, e.EventTypes) {
		e.EventTypes = types
		changed = append(changed, "event_types")
	}
	if in.Enabled != nil && *in.Enabled != e.Enabled {
		e.Enabled, e.DisabledReason = *in.Enabled, nil
		changed = append(changed, "enabled")
	}
	if len(changed) == 0 {
		return api.PatchWebhookEndpoint200JSONResponse{Body: webhookEndpointBody(e)}, nil
	}
	e, err = q.UpdateWebhookEndpoint(ctx, store.UpdateWebhookEndpointParams{
		ID: e.ID, Url: e.Url, EventTypes: e.EventTypes, Enabled: e.Enabled, DisabledReason: e.DisabledReason,
	})
	if err != nil {
		return nil, fmt.Errorf("update webhook endpoint: %w", err)
	}
	if err := audit(ctx, "webhook_endpoint.update", auditWebhookEndpoint, e.ID, changed); err != nil {
		return nil, err
	}
	return api.PatchWebhookEndpoint200JSONResponse{Body: webhookEndpointBody(e)}, nil
}

func (h *handlers) RotateWebhookSecret(ctx context.Context, req api.RotateWebhookSecretRequestObject) (api.RotateWebhookSecretResponseObject, error) {
	if h.webhookKeys == nil {
		return api.RotateWebhookSecret503ApplicationProblemPlusJSONResponse{
			ServiceUnavailableApplicationProblemPlusJSONResponse: api.ServiceUnavailableApplicationProblemPlusJSONResponse{
				Body: h.webhooksUnavailable(ctx),
			},
		}, nil
	}
	secret := webhook.NewSecret()
	sealed, keyID := h.webhookKeys.Seal(req.Id, secret)
	e, err := queries(ctx).RotateWebhookSecret(ctx, store.RotateWebhookSecretParams{ID: req.Id, SecretCiphertext: sealed, SecretKeyID: keyID})
	if errors.Is(err, pgx.ErrNoRows) {
		return api.RotateWebhookSecret404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: webhookEndpointNotFound(ctx)},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("rotate webhook secret: %w", err)
	}
	if err := audit(ctx, "webhook_endpoint.rotate_secret", auditWebhookEndpoint, e.ID, nil); err != nil {
		return nil, err
	}
	return api.RotateWebhookSecret200JSONResponse{Body: api.WebhookSecretRotated{
		Secret:                  nullable.NewNullableWithValue(webhook.FormatSecret(secret)),
		PreviousSecretExpiresAt: e.PreviousSecretExpiresAt.UTC(),
	}}, nil
}

func (h *handlers) ListWebhookEndpoints(ctx context.Context, req api.ListWebhookEndpointsRequestObject) (api.ListWebhookEndpointsResponseObject, error) {
	limit := defaultPageSize
	if req.Params.Limit != nil {
		limit = *req.Params.Limit // 1 to 100, checked by the contract
	}
	params := store.ListWebhookEndpointsParams{RowLimit: int32(limit + 1)} //nolint:gosec // at most 101
	filter := listFilter("webhook_endpoints")
	if req.Params.Cursor != nil {
		at, id, ok := decodeCursor(*req.Params.Cursor, filter)
		if !ok {
			return api.ListWebhookEndpoints400ApplicationProblemPlusJSONResponse{
				BadRequestApplicationProblemPlusJSONResponse: api.BadRequestApplicationProblemPlusJSONResponse{Body: wrongCursor(ctx)},
			}, nil
		}
		params.AfterCreatedAt, params.AfterID = &at, &id
	}
	rows, err := queries(ctx).ListWebhookEndpoints(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list webhook endpoints: %w", err)
	}
	next := nullable.NewNullNullable[api.NextCursor]()
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = nullable.NewNullableWithValue(encodeCursor(last.CreatedAt, last.ID, filter))
	}
	data := make([]api.WebhookEndpoint, 0, len(rows))
	for _, e := range rows {
		data = append(data, webhookEndpointBody(e))
	}
	return api.ListWebhookEndpoints200JSONResponse{Body: api.WebhookEndpointList{Data: data, NextCursor: next}}, nil
}

func (h *handlers) ListWebhookDeliveries(ctx context.Context, req api.ListWebhookDeliveriesRequestObject) (api.ListWebhookDeliveriesResponseObject, error) {
	limit := defaultPageSize
	if req.Params.Limit != nil {
		limit = *req.Params.Limit // 1 to 100, checked by the contract
	}
	params := store.ListWebhookDeliveriesParams{
		EndpointID: req.Id, Status: (*string)(req.Params.Status), RowLimit: int32(limit + 1), //nolint:gosec // at most 101
	}
	filters := []string{"endpoint=" + req.Id.String()}
	if params.Status != nil {
		filters = append(filters, "status="+*params.Status)
	}
	filter := listFilter("webhook_deliveries", filters...)
	if req.Params.Cursor != nil {
		at, id, ok := decodeCursor(*req.Params.Cursor, filter)
		if !ok {
			return api.ListWebhookDeliveries400ApplicationProblemPlusJSONResponse{
				BadRequestApplicationProblemPlusJSONResponse: api.BadRequestApplicationProblemPlusJSONResponse{Body: wrongCursor(ctx)},
			}, nil
		}
		params.AfterCreatedAt, params.AfterID = &at, &id
	}

	q := queries(ctx)
	if _, err := q.GetWebhookEndpoint(ctx, req.Id); errors.Is(err, pgx.ErrNoRows) {
		return api.ListWebhookDeliveries404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: webhookEndpointNotFound(ctx)},
		}, nil
	} else if err != nil {
		return nil, fmt.Errorf("read webhook endpoint: %w", err)
	}
	rows, err := q.ListWebhookDeliveries(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list webhook deliveries: %w", err)
	}
	next := nullable.NewNullNullable[api.NextCursor]()
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1].AppWebhookDelivery
		next = nullable.NewNullableWithValue(encodeCursor(last.CreatedAt, last.ID, filter))
	}
	data := make([]api.WebhookDelivery, 0, len(rows))
	for _, r := range rows {
		data = append(data, webhookDeliveryBody(r.AppWebhookDelivery, r.EventType))
	}
	return api.ListWebhookDeliveries200JSONResponse{Body: api.WebhookDeliveryList{Data: data, NextCursor: next}}, nil
}

// RedeliverWebhook starts the schedule of a dead delivery over (ADR 0009,
// W5), with a new message, because the old one was archived.
func (h *handlers) RedeliverWebhook(ctx context.Context, req api.RedeliverWebhookRequestObject) (api.RedeliverWebhookResponseObject, error) {
	q := queries(ctx)
	d, err := q.GetWebhookDeliveryForUpdate(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.RedeliverWebhook404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.NotFound, RequestID(ctx), "No such webhook delivery."),
			},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock webhook delivery: %w", err)
	}
	conflict := func(kind problem.Kind, detail string) (api.RedeliverWebhookResponseObject, error) {
		return api.RedeliverWebhook409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(kind, RequestID(ctx), detail),
			},
		}, nil
	}
	if status := d.AppWebhookDelivery.Status; status != "dead" {
		return conflict(problem.DeliveryNotDead, "This delivery is "+status+"; only a dead one can be sent again.")
	}
	if !d.EndpointEnabled {
		return conflict(problem.EndpointDisabled, "Enable the webhook endpoint first.")
	}
	restarted, err := q.RestartWebhookDelivery(ctx, req.Id)
	if err != nil {
		return nil, fmt.Errorf("restart webhook delivery: %w", err)
	}
	tr := tenantFrom(ctx)
	if err := worker.EnqueueDelivery(ctx, tr.tx, tr.tenant.ID, req.Id); err != nil {
		return nil, err
	}
	if err := audit(ctx, "webhook_delivery.redeliver", auditWebhookDelivery, req.Id, nil); err != nil {
		return nil, err
	}
	return api.RedeliverWebhook200JSONResponse{Body: webhookDeliveryBody(restarted, d.EventType)}, nil
}

// checkWebhookURL applies the rules the contract's pattern cannot express.
func checkWebhookURL(u *string) fieldErrors {
	var errs fieldErrors
	if u != nil {
		if wrong := webhook.CheckURL(*u); wrong != "" {
			errs.add("/url", codeURLNotAllowed, wrong)
		}
	}
	return errs
}

func (h *handlers) webhooksUnavailable(ctx context.Context) api.Problem {
	id := RequestID(ctx)
	h.log.Error("webhook secrets cannot be stored: JADE_WEBHOOK_KEYS is not set or not valid", "request_id", id)
	return problem.New(problem.WebhooksUnavailable, id, "This server has no key to encrypt webhook secrets with.")
}

func webhookEndpointNotFound(ctx context.Context) api.Problem {
	return problem.New(problem.NotFound, RequestID(ctx), "No such webhook endpoint.")
}

func wrongCursor(ctx context.Context) api.Problem {
	return problem.New(problem.BadRequest, RequestID(ctx),
		"The cursor is malformed or was issued for other filters. Start again without a cursor.")
}

func eventTypes(in *[]api.EventType) []string {
	out := []string{}
	if in != nil {
		for _, t := range *in {
			out = append(out, string(t))
		}
	}
	return out
}

func webhookEndpointBody(e store.AppWebhookEndpoint) api.WebhookEndpoint {
	types := make([]api.EventType, 0, len(e.EventTypes))
	for _, t := range e.EventTypes {
		types = append(types, api.EventType(t))
	}
	// An expired secret stays in the row until the next rotation, but signs
	// nothing any more.
	previous := e.PreviousSecretExpiresAt
	if previous != nil && !time.Now().Before(*previous) {
		previous = nil
	}
	return api.WebhookEndpoint{
		Id: e.ID, Url: e.Url, EventTypes: types, Enabled: e.Enabled, DisabledReason: orNull(e.DisabledReason),
		PreviousSecretExpiresAt: timeOrNull(previous), CreatedAt: e.CreatedAt.UTC(), UpdatedAt: e.UpdatedAt.UTC(),
	}
}

func webhookDeliveryBody(d store.AppWebhookDelivery, eventType string) api.WebhookDelivery {
	status := nullable.NewNullNullable[int]()
	if d.LastResponseStatus != nil {
		status = nullable.NewNullableWithValue(int(*d.LastResponseStatus))
	}
	return api.WebhookDelivery{
		Id: d.ID, EventId: d.EventID, EventType: api.EventType(eventType), EndpointId: d.EndpointID,
		Status: api.DeliveryStatus(d.Status), AttemptCount: int(d.AttemptCount),
		NextAttemptAt: timeOrNull(d.NextAttemptAt), LastAttemptAt: timeOrNull(d.LastAttemptAt),
		LastResponseStatus: status, LastError: orNull(d.LastError),
		SucceededAt: timeOrNull(d.SucceededAt), CreatedAt: d.CreatedAt.UTC(),
	}
}
