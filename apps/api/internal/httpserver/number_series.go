package httpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

const auditNumberSeries = "number_series"

// CreateNumberSeries adds a series whose numbers no other series of the
// tenant can give (ADR 0025, N1): an invoice number is given once
// (§ 14 Abs. 4 Nr. 4 UStG [UStG-14]). The database would refuse the second of
// two equal numbers, but only when the invoice is issued, and by then the
// series could never go on.
func (h *handlers) CreateNumberSeries(ctx context.Context, req api.CreateNumberSeriesRequestObject) (api.CreateNumberSeriesResponseObject, error) {
	in := req.Body
	q := queries(ctx)
	conflict := func(kind problem.Kind, detail string) (api.CreateNumberSeriesResponseObject, error) {
		return api.CreateNumberSeries409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(kind, RequestID(ctx), detail),
			},
		}, nil
	}
	if err := q.LockTenant(ctx); err != nil {
		return nil, fmt.Errorf("lock tenant: %w", err)
	}
	all, err := q.ListNumberSeries(ctx)
	if err != nil {
		return nil, fmt.Errorf("list number series: %w", err)
	}
	for _, s := range all {
		if s.Code == in.Code {
			return conflict(problem.ConflictSeriesCode, "The tenant already has a number series with this code.")
		}
	}
	for _, s := range all {
		if formatsCollide(s.Prefix, in.Prefix) {
			return conflict(problem.ConflictSeriesPrefix, fmt.Sprintf(
				"With this prefix, a number could be equal to one of the series %q, whose prefix is %q. End the prefix with a character that is not a digit, and that makes it different.",
				s.Code, s.Prefix))
		}
	}
	s, err := q.InsertNumberSeries(ctx, store.InsertNumberSeriesParams{
		Code: in.Code, Prefix: in.Prefix, Padding: int16(in.Padding), //nolint:gosec // 1 to 12, checked by the contract
	})
	if err != nil {
		return nil, fmt.Errorf("insert number series: %w", err)
	}
	if err := audit(ctx, "number_series.create", auditNumberSeries, s.ID, nil); err != nil {
		return nil, err
	}
	return api.CreateNumberSeries201JSONResponse{Body: numberSeriesBody(s)}, nil
}

// ListNumberSeries returns every series, the default one first.
func (h *handlers) ListNumberSeries(ctx context.Context, _ api.ListNumberSeriesRequestObject) (api.ListNumberSeriesResponseObject, error) {
	rows, err := queries(ctx).ListNumberSeries(ctx)
	if err != nil {
		return nil, fmt.Errorf("list number series: %w", err)
	}
	data := make([]api.NumberSeries, 0, len(rows))
	for _, s := range rows {
		data = append(data, numberSeriesBody(s))
	}
	var out api.ListNumberSeries200JSONResponse
	out.Body.Data = data
	return out, nil
}

// formatsCollide reports whether two prefixes could lead to the same number.
// A number is a prefix and then only digits. So two numbers can be equal only
// if the longer prefix is the shorter one and then only digits: R-2026 and 1
// is the same text as R- and 20261. Padding cannot help, because it stops at
// 12 digits and the counter does not.
func formatsCollide(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	rest, ok := strings.CutPrefix(b, a)
	return ok && strings.Trim(rest, "0123456789") == ""
}

func numberSeriesBody(s store.AppNumberSeries) api.NumberSeries {
	return api.NumberSeries{
		Id: s.ID, Code: s.Code, Prefix: s.Prefix, Padding: int(s.Padding), NextValue: s.NextValue, CreatedAt: s.CreatedAt.UTC(),
	}
}
