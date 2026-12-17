package cloud

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/xuri/excelize/v2"
)

type reportDef struct {
	Title   string
	Columns []string
	// Query receives $1 company, $2 from, $3 to; returns rows of columns in order.
	Query string
}

// All reports are tenant-scoped through tenantTx and filter on $1 explicitly.
var reports = map[string]reportDef{
	"daily-health": {"Daily CCTV health", []string{"Site", "Device", "Kind", "Check", "Status", "Detail", "Since"},
		`SELECT a.site_id, h.name, h.kind, h.check_id, h.status, h.detail, to_char(h.observed_at,'YYYY-MM-DD HH24:MI')
		 FROM device_health h JOIN agents a ON a.id=h.agent_id WHERE h.company_id=$1 AND $2::timestamptz IS NOT NULL AND $3::timestamptz IS NOT NULL
		 ORDER BY (h.status='PASS'), a.site_id, h.name, h.check_id`},
	"camera-availability": {"Camera availability", []string{"Site", "Camera", "Incidents", "Downtime (h)", "Availability %"},
		availabilityQuery("camera")},
	"nvr-availability": {"NVR availability", []string{"Site", "NVR", "Incidents", "Downtime (h)", "Availability %"},
		availabilityQuery("nvr")},
	"downtime": {"Device and site downtime", []string{"Site", "Device", "Check", "Severity", "Started", "Resolved", "Downtime (h)"},
		`SELECT a.site_id, i.name, i.check_id, i.severity, to_char(i.started_at,'YYYY-MM-DD HH24:MI'), COALESCE(to_char(i.resolved_at,'YYYY-MM-DD HH24:MI'),'open'),
		 round((EXTRACT(EPOCH FROM LEAST(COALESCE(i.resolved_at,now()),$3) - GREATEST(i.started_at,$2))/3600)::numeric,2)
		 FROM incidents i JOIN agents a ON a.id=i.agent_id WHERE i.company_id=$1 AND i.started_at < $3 AND COALESCE(i.resolved_at,now()) > $2
		 ORDER BY i.started_at`},
	"recording-integrity": {"Recording integrity", []string{"Site", "Device", "Check", "Current status", "Detail", "Fault incidents in period"},
		`SELECT a.site_id, h.name, h.check_id, h.status, h.detail,
		 (SELECT count(*) FROM incidents i WHERE i.agent_id=h.agent_id AND i.device_id=h.device_id AND i.check_id=h.check_id AND i.started_at BETWEEN $2 AND $3)
		 FROM device_health h JOIN agents a ON a.id=h.agent_id
		 WHERE h.company_id=$1 AND h.check_id IN ('recording','video-loss','disk-health','channel-health') ORDER BY a.site_id, h.name`},
	"technician-performance": {"Technician performance", []string{"Technician", "Assigned", "Resolved", "Avg time to resolve (h)"},
		`SELECT u.name, count(*), count(i.resolved_at),
		 round((avg(EXTRACT(EPOCH FROM i.resolved_at - i.started_at)) FILTER (WHERE i.resolved_at IS NOT NULL)/3600)::numeric,2)
		 FROM incidents i JOIN users u ON u.id=i.assignee_id WHERE i.company_id=$1 AND i.started_at BETWEEN $2 AND $3
		 GROUP BY u.name ORDER BY count(*) DESC`},
	"incident-resolution": {"Incident resolution", []string{"Severity", "Opened", "Resolved", "Open", "Avg time to acknowledge (min)", "Avg time to resolve (h)"},
		`SELECT i.severity, count(*), count(i.resolved_at), count(*) FILTER (WHERE i.resolved_at IS NULL),
		 round((avg(EXTRACT(EPOCH FROM i.acknowledged_at - i.started_at)) FILTER (WHERE i.acknowledged_at IS NOT NULL)/60)::numeric,1),
		 round((avg(EXTRACT(EPOCH FROM i.resolved_at - i.started_at)) FILTER (WHERE i.resolved_at IS NOT NULL)/3600)::numeric,2)
		 FROM incidents i WHERE i.company_id=$1 AND i.started_at BETWEEN $2 AND $3 GROUP BY i.severity ORDER BY i.severity`},
	"notification-usage": {"SMS and notification usage", []string{"Channel", "Status", "Messages", "Cost"},
		`SELECT channel, status, count(*), round(sum(cost_micros)/1000000.0,4) FROM notifications
		 WHERE company_id=$1 AND created_at BETWEEN $2 AND $3 GROUP BY channel, status ORDER BY channel, status`},
	"monthly-health": {"Monthly customer health", []string{"Metric", "Value"},
		`SELECT 'Sites', count(*)::text FROM sites WHERE company_id=$1
		 UNION ALL SELECT 'Cameras', count(*)::text FROM devices WHERE company_id=$1 AND kind='camera'
		 UNION ALL SELECT 'NVRs', count(*)::text FROM devices WHERE company_id=$1 AND kind='nvr'
		 UNION ALL SELECT 'Incidents opened', count(*)::text FROM incidents WHERE company_id=$1 AND started_at BETWEEN $2 AND $3
		 UNION ALL SELECT 'Incidents resolved', count(*)::text FROM incidents WHERE company_id=$1 AND resolved_at BETWEEN $2 AND $3
		 UNION ALL SELECT 'Critical incidents', count(*)::text FROM incidents WHERE company_id=$1 AND severity='critical' AND started_at BETWEEN $2 AND $3
		 UNION ALL SELECT 'Total downtime (h)', COALESCE(round((sum(EXTRACT(EPOCH FROM LEAST(COALESCE(resolved_at,now()),$3)-GREATEST(started_at,$2)))/3600)::numeric,1),0)::text
		   FROM incidents WHERE company_id=$1 AND started_at < $3 AND COALESCE(resolved_at,now()) > $2
		 UNION ALL SELECT 'Notifications sent', count(*)::text FROM notifications WHERE company_id=$1 AND sent_at BETWEEN $2 AND $3`},
}

// availabilityQuery reports per-device availability from connectivity incidents.
func availabilityQuery(kind string) string {
	return fmt.Sprintf(`SELECT a.site_id, d.name, count(i.id),
		round((COALESCE(sum(EXTRACT(EPOCH FROM LEAST(COALESCE(i.resolved_at,now()),$3)-GREATEST(i.started_at,$2,d.first_seen))),0)/3600)::numeric,2),
		round((100*(1-LEAST(1,COALESCE(sum(EXTRACT(EPOCH FROM LEAST(COALESCE(i.resolved_at,now()),$3)-GREATEST(i.started_at,$2,d.first_seen))),0)
		  / GREATEST(1,EXTRACT(EPOCH FROM LEAST($3,now())-GREATEST($2,d.first_seen))))))::numeric,2)
		FROM devices d JOIN agents a ON a.id=d.agent_id
		LEFT JOIN incidents i ON i.agent_id=d.agent_id AND i.device_id=d.device_id AND i.check_id='connectivity'
		  AND i.started_at < $3 AND COALESCE(i.resolved_at,now()) > $2
		WHERE d.company_id=$1 AND d.kind='%s' AND d.first_seen < $3
		GROUP BY a.site_id, d.name, d.first_seen ORDER BY 5, a.site_id, d.name`, kind)
}

func reportRange(r *http.Request) (time.Time, time.Time, error) {
	to := time.Now().UTC()
	from := to.Add(-30 * 24 * time.Hour)
	parse := func(v string) (time.Time, error) {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t, nil
		}
		return time.Parse("2006-01-02", v)
	}
	var err error
	if v := r.URL.Query().Get("from"); v != "" {
		if from, err = parse(v); err != nil {
			return from, to, errInvalid("from must be YYYY-MM-DD or RFC3339")
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if to, err = parse(v); err != nil {
			return from, to, errInvalid("to must be YYYY-MM-DD or RFC3339")
		}
		if len(v) == 10 {
			to = to.Add(24*time.Hour - time.Second)
		}
	}
	if !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		return from, to, errInvalid("Date range must be positive and at most 400 days")
	}
	return from, to, nil
}

func (s *Server) report(w http.ResponseWriter, r *http.Request, ses *session) error {
	kind := r.PathValue("kind")
	def, ok := reports[kind]
	if !ok {
		return errNotFound
	}
	from, to, err := reportRange(r)
	if err != nil {
		return err
	}
	var rows [][]any
	err = s.tenantTx(r.Context(), ses.Company, func(tx *sql.Tx) error {
		lim, err := companyLimits(r.Context(), tx, ses.Company)
		if err != nil {
			return err
		}
		if !lim.Reports && kind != "daily-health" {
			return errLimit("Reports are not included in your package (daily health report is always available)")
		}
		res, err := tx.QueryContext(r.Context(), def.Query, ses.Company, from, to)
		if err != nil {
			return err
		}
		defer res.Close()
		for res.Next() {
			vals := make([]any, len(def.Columns))
			ptrs := make([]any, len(vals))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err = res.Scan(ptrs...); err != nil {
				return err
			}
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			rows = append(rows, vals)
		}
		return res.Err()
	})
	if err != nil {
		return err
	}
	s.platformAudit(r.Context(), ses.Company, ses, "report.exported", kind, map[string]string{"format": r.URL.Query().Get("format")})
	name := fmt.Sprintf("venus-guard-%s-%s", kind, to.Format("20060102"))
	switch r.URL.Query().Get("format") {
	case "", "json":
		if rows == nil {
			rows = [][]any{}
		}
		reply(w, map[string]any{"kind": kind, "title": def.Title, "from": from, "to": to, "columns": def.Columns, "rows": rows})
		return nil
	case "csv":
		var buf bytes.Buffer
		cw := csv.NewWriter(&buf)
		cw.Write(def.Columns)
		for _, row := range rows {
			cw.Write(stringsOf(row))
		}
		cw.Flush()
		return download(w, name+".csv", "text/csv; charset=utf-8", buf.Bytes())
	case "xlsx":
		b, err := renderXLSX(def, rows, from, to)
		if err != nil {
			return err
		}
		return download(w, name+".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", b)
	case "pdf":
		b, err := renderPDF(def, rows, from, to)
		if err != nil {
			return err
		}
		return download(w, name+".pdf", "application/pdf", b)
	}
	return errInvalid("format must be json, csv, xlsx or pdf")
}

// stringsOf formats cells; values starting with formula characters are
// prefixed to prevent CSV/Excel formula injection.
func stringsOf(row []any) []string {
	out := make([]string, len(row))
	for i, v := range row {
		s := ""
		switch x := v.(type) {
		case nil:
		case time.Time:
			s = x.UTC().Format("2006-01-02 15:04")
		default:
			s = fmt.Sprint(x)
		}
		if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
			if _, err := fmt.Sscanf(s, "%f", new(float64)); err != nil {
				s = "'" + s
			}
		}
		out[i] = s
	}
	return out
}

func download(w http.ResponseWriter, name, contentType string, b []byte) error {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, err := w.Write(b)
	return err
}

func renderXLSX(def reportDef, rows [][]any, from, to time.Time) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := "Report"
	f.SetSheetName("Sheet1", sheet)
	f.SetCellValue(sheet, "A1", "Venus Guard – "+def.Title)
	f.SetCellValue(sheet, "A2", fmt.Sprintf("Period %s to %s (UTC)", from.Format("2006-01-02"), to.Format("2006-01-02")))
	bold, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	for i, c := range def.Columns {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		f.SetCellValue(sheet, cell, c)
		f.SetCellStyle(sheet, cell, cell, bold)
	}
	for r, row := range rows {
		for c, v := range stringsOf(row) {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+5)
			var num float64
			if _, err := fmt.Sscanf(v, "%g", &num); err == nil && fmt.Sprint(row[c]) == v && !strings.ContainsAny(v, ":- ") {
				f.SetCellValue(sheet, cell, num)
			} else {
				f.SetCellValue(sheet, cell, v)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderPDF(def reportDef, rows [][]any, from, to time.Time) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetTitle("Venus Guard - "+def.Title, true)
	pdf.SetAuthor("ATOVA Technologies Ltd", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.AddPage()
	pdf.SetFont("Helvetica", "B", 15)
	pdf.Cell(0, 9, tr("Venus Guard - "+def.Title))
	pdf.Ln(8)
	pdf.SetFont("Helvetica", "", 9)
	pdf.Cell(0, 6, fmt.Sprintf("Period %s to %s (UTC). Generated %s.", from.Format("2006-01-02"), to.Format("2006-01-02"), time.Now().UTC().Format("2006-01-02 15:04")))
	pdf.Ln(9)
	width := 277.0 / float64(len(def.Columns))
	header := func() {
		pdf.SetFont("Helvetica", "B", 8)
		pdf.SetFillColor(230, 233, 240)
		for _, c := range def.Columns {
			pdf.CellFormat(width, 7, tr(c), "1", 0, "L", true, 0, "")
		}
		pdf.Ln(-1)
		pdf.SetFont("Helvetica", "", 8)
	}
	header()
	for _, row := range rows {
		if pdf.GetY() > 190 {
			pdf.AddPage()
			header()
		}
		for _, v := range stringsOf(row) {
			if len(v) > 60 {
				v = v[:57] + "..."
			}
			pdf.CellFormat(width, 6, tr(v), "1", 0, "L", false, 0, "")
		}
		pdf.Ln(-1)
	}
	if len(rows) == 0 {
		pdf.Cell(0, 8, "No data for this period.")
	}
	var buf bytes.Buffer
	err := pdf.Output(&buf)
	return buf.Bytes(), err
}
