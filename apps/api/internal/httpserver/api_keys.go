package httpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oapi-codegen/nullable"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/apikey"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

// maxActiveKeys is how many keys of a tenant can work at the same time (ADR
// 0025, K2). It is enough for one key per service and for rotating each.
const maxActiveKeys = 20

const auditAPIKey = "api_key"

// CreateApiKey makes a key and shows it in this one response. The database
// gets its hash, and the idempotency record a copy without it.
func (h *handlers) CreateApiKey(ctx context.Context, req api.CreateApiKeyRequestObject) (api.CreateApiKeyResponseObject, error) {
	in := req.Body
	var expiresAt *time.Time
	if at, err := in.ExpiresAt.Get(); err == nil { // neither absent nor null
		// In UTC the year can be one more, and JSON has room for four digits.
		if !at.After(time.Now()) || at.Year() > 9998 {
			var errs fieldErrors
			errs.add("/expires_at", codeOutOfRange, "expires_at must be in the future, and before the year 9999.")
			return api.CreateApiKey422ApplicationProblemPlusJSONResponse{
				UnprocessableContentApplicationProblemPlusJSONResponse: api.UnprocessableContentApplicationProblemPlusJSONResponse{
					Body: errs.problem(ctx, problem.ValidationFailed),
				},
			}, nil
		}
		expiresAt = &at
	}
	valid, err := lockAPIKeys(ctx)
	if err != nil {
		return nil, err
	}
	if !valid {
		return api.CreateApiKey401ApplicationProblemPlusJSONResponse{
			UnauthorizedApplicationProblemPlusJSONResponse: keyRevokedMeanwhile(ctx),
		}, nil
	}
	q := queries(ctx)
	active, err := q.CountActiveAPIKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("count api keys: %w", err)
	}
	if active >= maxActiveKeys {
		return api.CreateApiKey409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.LimitReached, RequestID(ctx), fmt.Sprintf(
					"A tenant can have %d active API keys. Revoke one that is not used any more.", maxActiveKeys)),
			},
		}, nil
	}
	key, hash := apikey.Generate()
	k, err := q.InsertAPIKey(ctx, store.InsertAPIKeyParams{Name: in.Name, Prefix: key.Prefix, SecretHash: hash[:], ExpiresAt: expiresAt})
	if err != nil {
		return nil, fmt.Errorf("insert api key: %w", err)
	}
	if err := audit(ctx, "api_key.create", auditAPIKey, k.ID, nil); err != nil {
		return nil, err
	}
	b := apiKeyBody(k)
	return api.CreateApiKey201JSONResponse{Body: api.ApiKeyCreated{
		Id: b.Id, Name: b.Name, Prefix: b.Prefix, ExpiresAt: b.ExpiresAt, RevokedAt: b.RevokedAt,
		LastUsedAt: b.LastUsedAt, CreatedAt: b.CreatedAt,
		Key: nullable.NewNullableWithValue(key.Full),
	}}, nil
}

// RevokeApiKey ends a key. A key cannot revoke itself, so a tenant always
// keeps one that works: the one that asks. That holds for two keys that
// revoke each other at the same time, too, because lockAPIKeys lets only the
// first one through (ADR 0025, K3).
func (h *handlers) RevokeApiKey(ctx context.Context, req api.RevokeApiKeyRequestObject) (api.RevokeApiKeyResponseObject, error) {
	if req.Id == tenantFrom(ctx).keyID {
		return api.RevokeApiKey409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.CannotRevokeCurrentKey, RequestID(ctx), "This request uses that key. Revoke it with another one."),
			},
		}, nil
	}
	valid, err := lockAPIKeys(ctx)
	if err != nil {
		return nil, err
	}
	if !valid {
		return api.RevokeApiKey401ApplicationProblemPlusJSONResponse{
			UnauthorizedApplicationProblemPlusJSONResponse: keyRevokedMeanwhile(ctx),
		}, nil
	}
	q := queries(ctx)
	k, err := q.GetAPIKey(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.RevokeApiKey404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.NotFound, RequestID(ctx), "No such API key."),
			},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read api key: %w", err)
	}
	if k.RevokedAt == nil {
		if k, err = q.RevokeAPIKey(ctx, k.ID); err != nil {
			return nil, fmt.Errorf("revoke api key: %w", err)
		}
		if err := audit(ctx, "api_key.revoke", auditAPIKey, k.ID, nil); err != nil {
			return nil, err
		}
	}
	return api.RevokeApiKey200JSONResponse{Body: apiKeyBody(k)}, nil
}

// ListApiKeys returns the keys, newest first, revoked and expired ones too.
func (h *handlers) ListApiKeys(ctx context.Context, req api.ListApiKeysRequestObject) (api.ListApiKeysResponseObject, error) {
	limit := defaultPageSize
	if req.Params.Limit != nil {
		limit = *req.Params.Limit // 1 to 100, checked by the contract
	}
	params := store.ListAPIKeysParams{RowLimit: int32(limit + 1)} //nolint:gosec // at most 101
	filter := listFilter("api_keys")
	if req.Params.Cursor != nil {
		at, id, ok := decodeCursor(*req.Params.Cursor, filter)
		if !ok {
			return api.ListApiKeys400ApplicationProblemPlusJSONResponse{
				BadRequestApplicationProblemPlusJSONResponse: api.BadRequestApplicationProblemPlusJSONResponse{Body: wrongCursor(ctx)},
			}, nil
		}
		params.AfterCreatedAt, params.AfterID = &at, &id
	}
	rows, err := queries(ctx).ListAPIKeys(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	next := nullable.NewNullNullable[api.NextCursor]()
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = nullable.NewNullableWithValue(encodeCursor(last.CreatedAt, last.ID, filter))
	}
	data := make([]api.ApiKey, 0, len(rows))
	for _, k := range rows {
		data = append(data, apiKeyBody(k))
	}
	return api.ListApiKeys200JSONResponse{Body: api.ApiKeyList{Data: data, NextCursor: next}}, nil
}

// lockAPIKeys lets the requests that change a tenant's keys run one after
// another, and reports whether the key of this request is still valid. It was
// when the request began, but another request may have revoked it since. Other
// requests may finish then; one that creates or revokes keys may not, or a
// stolen key could outlive its revocation through a successor (ADR 0025, K4).
func lockAPIKeys(ctx context.Context) (bool, error) {
	q := queries(ctx)
	if err := q.LockTenant(ctx); err != nil {
		return false, fmt.Errorf("lock tenant: %w", err)
	}
	own, err := q.GetAPIKey(ctx, tenantFrom(ctx).keyID)
	if err != nil {
		return false, fmt.Errorf("read the request's api key: %w", err)
	}
	return own.RevokedAt == nil, nil
}

// keyRevokedMeanwhile is the answer that authenticate would give now.
func keyRevokedMeanwhile(ctx context.Context) api.UnauthorizedApplicationProblemPlusJSONResponse {
	scheme := "Bearer"
	return api.UnauthorizedApplicationProblemPlusJSONResponse{
		Body:    problem.New(problem.Unauthorized, RequestID(ctx), unauthorizedDetail),
		Headers: api.UnauthorizedResponseHeaders{WWWAuthenticate: &scheme},
	}
}

func apiKeyBody(k store.AppApiKey) api.ApiKey {
	return api.ApiKey{
		Id: k.ID, Name: k.Name, Prefix: k.Prefix, ExpiresAt: timeOrNull(k.ExpiresAt), RevokedAt: timeOrNull(k.RevokedAt),
		LastUsedAt: timeOrNull(k.LastUsedAt), CreatedAt: k.CreatedAt.UTC(),
	}
}
