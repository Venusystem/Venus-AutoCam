package cloud

import (
	"encoding/json"
	"net/http"
)

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	company, e := s.company(r)
	if e != nil {
		http.Error(w, "unauthorized", 401)
		return
	}
	var raw []byte
	e = s.DB.QueryRowContext(r.Context(), `SELECT jsonb_build_object(
 'sites',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',a.site_id,'agent',a.id,'reachable',a.last_seen>now()-interval '3 minutes','last_seen',a.last_seen)) FROM agents a WHERE a.company_id=$1),'[]'::jsonb),
 'checks',COALESCE((SELECT jsonb_agg(jsonb_build_object('site',a.site_id,'agent',a.id,'device_id',h.device_id,'name',h.name,'kind',h.kind,'parent_id',h.parent_id,'check_id',h.check_id,'status',CASE WHEN a.last_seen<=now()-interval '3 minutes' THEN 'UNKNOWN' ELSE h.status END,'detail',h.detail,'at',h.observed_at)) FROM device_health h JOIN agents a ON a.id=h.agent_id WHERE a.company_id=$1),'[]'::jsonb),
 'incidents',COALESCE((SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT i.id,a.site_id,i.device_id,i.check_id,i.name,i.started_at,i.resolved_at FROM incidents i JOIN agents a ON a.id=i.agent_id WHERE a.company_id=$1 ORDER BY i.id DESC LIMIT 100) x),'[]'::jsonb)
 )`, company).Scan(&raw)
	if e != nil {
		http.Error(w, "database error", 500)
		return
	}
	reply(w, json.RawMessage(raw))
}
