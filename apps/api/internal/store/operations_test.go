package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
)

// operationsStatus reads the numbers as jade_api, inside tx.
func operationsStatus(ctx context.Context, tx pgx.Tx) (map[string]int64, error) {
	if _, err := tx.Exec(ctx, "set local role jade_api"); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "select name, value from app.operations_status()")
	if err != nil {
		return nil, err
	}
	got := map[string]int64{}
	var name string
	var value int64
	if _, err := pgx.ForEachRow(rows, []any{&name, &value}, func() error { got[name] = value; return nil }); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "set local role postgres")
	return got, err
}

// ADR 0027, criterion 2. Other tests change the same tables at the same time,
// so each case works in one snapshot and compares before and after.
func TestOperationsStatus(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	admin, api := dbtest.AdminPool(t), dbtest.APIPool(t)
	ten, other := newTenant(t, admin, "DE"), newTenant(t, admin, "DE")
	fillTenant(t, api, ten)
	fillTenant(t, api, other)

	// Each runs with $1 = the tenant.
	const (
		deadDelivery = `update app.webhook_deliveries set status = 'dead', next_attempt_at = null where tenant_id = $1`
		cronRun      = `insert into cron.job_run_details (jobid, runid, job_pid, database, username, command, status, start_time, end_time)
			select 900000 + $2, 900000000 + $3, 1, 'postgres', 'postgres', 'select 1', $4, now(), now() where $1::uuid is not null`
	)
	type stmt struct {
		sql  string
		args []any
	}
	// Nothing that another test sent counts in the cases about deliveries.
	noOtherDeliveries := stmt{sql: `update app.webhook_deliveries set status = 'pending', succeeded_at = null where tenant_id <> $1`}

	for _, c := range []struct {
		name  string
		setup []stmt
		steps []stmt
		check string
		want  int64 // the change
	}{
		{"a failed file", nil, []stmt{{sql: `update app.invoice_file_jobs set status = 'failed' where tenant_id = $1`}}, "failed_files", 1},
		{"a pending file", nil, []stmt{{sql: `update app.invoice_file_jobs set status = 'pending' where tenant_id = $1`}}, "failed_files", 0},
		{"a dead delivery", []stmt{noOtherDeliveries}, []stmt{{sql: deadDelivery}}, "dead_deliveries", 1},
		{"a dead delivery of last week", []stmt{noOtherDeliveries, {sql: `alter table app.webhook_deliveries disable trigger user`}}, []stmt{
			{sql: `update app.webhook_deliveries set status = 'dead', updated_at = now() - interval '25 hours' where tenant_id = $1`},
		}, "dead_deliveries", 0},
		{"a dead delivery while others arrive", []stmt{noOtherDeliveries}, []stmt{
			{sql: deadDelivery},
			{`update app.webhook_deliveries set status = 'succeeded', succeeded_at = now() where tenant_id <> $1 and tenant_id = $2`, []any{other.ID}},
		}, "dead_deliveries", 0},
		{"a job whose last run failed", nil, []stmt{
			{cronRun, []any{1, 1, "succeeded"}}, {cronRun, []any{1, 2, "failed"}}, {cronRun, []any{1, 3, "running"}},
		}, "failing_jobs", 1},
		{"a job that works again", nil, []stmt{
			{cronRun, []any{1, 1, "failed"}}, {cronRun, []any{1, 2, "succeeded"}},
		}, "failing_jobs", 0},
		{"a stored file", nil, []stmt{{sql: `insert into storage.objects (bucket_id, name, metadata)
			values ('invoice-files', $1::uuid::text || '/status-test', '{"size": 12345}')`}}, "storage_bytes", 12345},
	} {
		t.Run(c.name, func(t *testing.T) {
			dbtest.RolledBack(t, admin, func(tx pgx.Tx) error {
				exec := func(steps []stmt) error {
					for _, s := range steps {
						args := append([]any{ten.ID}, s.args...)
						if !strings.Contains(s.sql, "$1") {
							args = nil
						}
						if _, err := tx.Exec(ctx, s.sql, args...); err != nil {
							return err
						}
					}
					return nil
				}
				if err := exec(c.setup); err != nil {
					return err
				}
				before, err := operationsStatus(ctx, tx)
				if err != nil {
					return err
				}
				if err := exec(c.steps); err != nil {
					return err
				}
				after, err := operationsStatus(ctx, tx)
				if err != nil {
					return err
				}
				if got := after[c.check] - before[c.check]; got != c.want {
					t.Errorf("%s went from %d to %d, want a change of %d", c.check, before[c.check], after[c.check], c.want)
				}
				return nil
			})
		})
	}
}

func TestOperationsStatusQueueAgeAndSize(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	admin := dbtest.AdminPool(t)
	var queues []string
	err := admin.QueryRow(ctx, "select array_agg(queue_name::text order by queue_name) from pgmq.meta").Scan(&queues)
	if err != nil || len(queues) < 3 {
		t.Fatalf("queues = %v, err %v", queues, err)
	}
	const tenDays = 10 * 24 * 3600
	for _, queue := range queues {
		dbtest.RolledBack(t, admin, func(tx pgx.Tx) error {
			// ready is relative to now; every message was sent 20 days ago.
			send := func(ready string) error {
				var id int64
				if err := tx.QueryRow(ctx, "select pgmq.send($1, jsonb_build_object('test', $2::text))", queue, uuid.NewString()).Scan(&id); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, "update "+pgx.Identifier{"pgmq", "q_" + queue}.Sanitize()+
					" set enqueued_at = now() - interval '20 days', vt = now() + $2::text::interval where msg_id = $1", id, ready)
				return err
			}
			// A message that waits for its next try is not late.
			if err := send("15 days"); err != nil {
				return err
			}
			got, err := operationsStatus(ctx, tx)
			if err != nil {
				return err
			}
			if got["queue_age_seconds"] >= tenDays {
				t.Errorf("%s: a message that waits on purpose counts as %d s late", queue, got["queue_age_seconds"])
			}
			for _, ready := range []string{"-10 days", "-9 days"} {
				if err := send(ready); err != nil {
					return err
				}
			}
			if got, err = operationsStatus(ctx, tx); err != nil {
				return err
			}
			if got["queue_age_seconds"] != tenDays {
				t.Errorf("%s: queue_age_seconds = %d, want %d", queue, got["queue_age_seconds"], tenDays)
			}
			var names []string
			for name := range got {
				names = append(names, name)
			}
			slices.Sort(names)
			want := []string{"database_bytes", "dead_deliveries", "failed_files", "failing_jobs", "queue_age_seconds", "storage_bytes"}
			if !slices.Equal(names, want) || got["database_bytes"] < 1_000_000 {
				t.Errorf("status = %v", got)
			}
			return nil
		})
	}
}

// Criterion 4: the history of pg_cron does not grow for ever, and the last
// days stay readable.
func TestOldCronRunsAreDeleted(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	admin := dbtest.AdminPool(t)
	dbtest.RolledBack(t, admin, func(tx pgx.Tx) error {
		var command string
		if err := tx.QueryRow(ctx, "select command from cron.job where jobname = 'jade-delete-old-cron-runs' and schedule = '53 3 * * *'").Scan(&command); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into cron.job_run_details (jobid, runid, status, start_time, end_time)
			select 900001, 900001000 + days, 'succeeded', at, at
			from unnest(array[2, 4]) as days, lateral (select now() - make_interval(days => days)) as t (at)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, command); err != nil {
			return err
		}
		var left []int64
		err := tx.QueryRow(ctx, "select array_agg(runid - 900001000) from cron.job_run_details where jobid = 900001").Scan(&left)
		if !slices.Equal(left, []int64{2}) {
			t.Errorf("runs of 2 and 4 days ago: %v are left, want the first", left)
		}
		return err
	})
}
