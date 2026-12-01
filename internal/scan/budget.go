package scan

import (
	"context"
	"time"
)

// expire fences work and records unresolved evidence when a traversal exceeds
// its configured wall-clock budget. Previously committed nodes remain usable.
func (r *Repository) expire(ctx context.Context, id string, budget time.Duration) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var overdue bool
	err = tx.QueryRow(ctx, `SELECT started_at IS NOT NULL AND started_at+make_interval(secs=>$2)<=clock_timestamp() FROM scans WHERE id=$1 FOR UPDATE`, id, budget.Seconds()).Scan(&overdue)
	if err != nil {
		return err
	}
	if !overdue {
		return nil
	}
	_, err = tx.Exec(ctx, `WITH stopped AS (
 UPDATE jobs SET status='dead_lettered',lease_token=NULL,lease_until=NULL,last_error='scan traversal time budget exceeded',finished_at=clock_timestamp()
 WHERE scan_id=$1 AND status IN ('pending','running') RETURNING *)
 INSERT INTO unresolved_dependencies(scan_id,job_id,from_name,from_version,name,declared_range,kind,reason)
 SELECT scan_id,id,COALESCE(payload->>'FromName',''),COALESCE(payload->>'FromVersion',''),COALESCE(payload->>'Name',''),COALESCE(payload->>'Version',''),COALESCE(payload->>'Kind',''),'scan traversal time budget exceeded' FROM stopped ON CONFLICT DO NOTHING`, id)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO dlq(job_id,job_type,payload,attempts,error)
 SELECT id,type,payload,attempts,last_error FROM jobs j WHERE scan_id=$1 AND status='dead_lettered' AND last_error='scan traversal time budget exceeded' AND NOT EXISTS(SELECT 1 FROM dlq WHERE job_id=j.id)`, id)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
