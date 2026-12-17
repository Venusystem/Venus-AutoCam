package cloud

import (
	"database/sql"
	"encoding/json"
	"net/http"
)

// trendQuery estimates daily camera availability from connectivity incident
// downtime over the currently licensed camera count. Days before the first
// device was seen are null rather than 100%.
const trendQuery = `WITH days AS (
	  SELECT d::date AS day, (d::timestamp AT TIME ZONE 'UTC') AS d0, (d::timestamp AT TIME ZONE 'UTC') + interval '1 day' AS d1
	  FROM generate_series((now() AT TIME ZONE 'UTC')::date - 29, (now() AT TIME ZONE 'UTC')::date, interval '1 day') d),
	cams AS (SELECT count(*) AS n FROM devices WHERE company_id=$1 AND kind='camera' AND licensed),
	first AS (SELECT min(first_seen) AS f FROM devices WHERE company_id=$1)
	SELECT to_char(day,'YYYY-MM-DD') AS day,
	  CASE WHEN cams.n=0 OR first.f IS NULL OR d1 <= first.f THEN NULL ELSE
	    round((100*(1 - LEAST(1, COALESCE((SELECT sum(EXTRACT(EPOCH FROM LEAST(COALESCE(i.resolved_at,now()),d1) - GREATEST(i.started_at,d0,first.f)))
	      FROM incidents i WHERE i.company_id=$1 AND i.kind='camera' AND i.check_id='connectivity'
	      AND i.started_at < d1 AND COALESCE(i.resolved_at,now()) > GREATEST(d0,first.f)),0)
	      / (cams.n * GREATEST(1,EXTRACT(EPOCH FROM LEAST(d1,now()) - GREATEST(d0,first.f)))))))::numeric, 2) END AS availability_pct,
	  (SELECT count(*) FROM incidents i WHERE i.company_id=$1 AND i.started_at >= d0 AND i.started_at < d1) AS incidents_opened
	FROM days, cams, first ORDER BY day`

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, ses *session) error {
	return s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		ctx := r.Context()
		devices, err := listJSON(ctx, tx, deviceQuery, ses.Company)
		if err != nil {
			return err
		}
		sites, err := listJSON(ctx, tx, siteQuery, ses.Company)
		if err != nil {
			return err
		}
		incidents, err := listJSON(ctx, tx, "SELECT "+incidentColumns+incidentFrom+
			"WHERE i.company_id=$1 AND (i.resolved_at IS NULL OR i.resolved_at > now()-interval '7 days') ORDER BY i.resolved_at IS NULL DESC, i.id DESC LIMIT 100", ses.Company)
		if err != nil {
			return err
		}
		trend, err := listJSON(ctx, tx, trendQuery, ses.Company)
		if err != nil {
			return err
		}
		notifications, err := listJSON(ctx, tx, notificationQuery+" LIMIT 20", ses.Company)
		if err != nil {
			return err
		}
		var summary []byte
		err = tx.QueryRowContext(ctx, `WITH d AS (`+deviceQuery+`)
			SELECT jsonb_build_object(
			  'cameras_total', count(*) FILTER (WHERE kind='camera'),
			  'cameras_healthy', count(*) FILTER (WHERE kind='camera' AND health='healthy'),
			  'cameras_offline', count(*) FILTER (WHERE kind='camera' AND health='offline'),
			  'cameras_degraded', count(*) FILTER (WHERE kind='camera' AND health='degraded'),
			  'cameras_unverified', count(*) FILTER (WHERE kind='camera' AND health IN ('unverified','parent_unavailable','unlicensed')),
			  'nvrs_online', count(*) FILTER (WHERE kind='nvr' AND health IN ('healthy','degraded')),
			  'nvrs_offline', count(*) FILTER (WHERE kind='nvr' AND health='offline'),
			  'sites_total', (SELECT count(*) FROM sites WHERE company_id=$1),
			  'sites_reachable', (SELECT count(DISTINCT site_id) FROM agents WHERE company_id=$1 AND status='active' AND last_seen > now()-interval '3 minutes'),
			  'recording_faults', (SELECT count(*) FROM device_health WHERE company_id=$1 AND check_id IN ('recording','video-loss') AND status='FAIL'),
			  'storage_faults', (SELECT count(*) FROM device_health WHERE company_id=$1 AND check_id='disk-health' AND status='FAIL'),
			  'active_incidents', (SELECT count(*) FROM incidents WHERE company_id=$1 AND resolved_at IS NULL))
			FROM d`, ses.Company).Scan(&summary)
		if err != nil {
			return err
		}
		reply(w, map[string]json.RawMessage{"summary": summary, "sites": sites, "devices": devices,
			"incidents": incidents, "trend": trend, "notifications": notifications})
		return nil
	})
}
