package logic

import (
	"encoding/json"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
)

// JSON null and absent numbers otherwise decode to zero. Check their presence
// on historical reads, without changing the published JSON or its checksum.
type storedPeriod types.ReportPeriodicData

func (d *storedPeriod) UnmarshalJSON(raw []byte) error {
	var fields struct {
		Method json.RawMessage   `json:"readConsistency"`
		Assets *int64            `json:"newAssets"`
		Fixed  *int64            `json:"fixed"`
		Risks  *int64            `json:"newVulns"`
		Levels map[string]*int64 `json:"newVulnsBySeverity"`
		Trend  struct {
			Assets *int64 `json:"newAssetsDelta"`
			Risks  *int64 `json:"newVulnsDelta"`
			Fixed  *int64 `json:"fixedDelta"`
		} `json:"trend"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if fields.Assets == nil || fields.Fixed == nil || fields.Risks == nil || fields.Levels == nil {
		return model.ErrReportVersionMismatch
	}
	for name, count := range fields.Levels {
		if count == nil || model.NormalizeVulSeverity(name) != name {
			return model.ErrReportVersionMismatch
		}
	}
	var data types.ReportPeriodicData
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	if fields.Method != nil && data.ReadConsistency == "" {
		return model.ErrReportVersionMismatch
	}
	if data.PrevStart != "" && (fields.Trend.Assets == nil || fields.Trend.Risks == nil || fields.Trend.Fixed == nil) {
		return model.ErrReportVersionMismatch
	}
	if data.TopItems == nil {
		data.TopItems = []types.ReportPeriodicItem{}
	}
	*d = storedPeriod(data)
	return nil
}

func periodicItemTime(value string) (time.Time, error) {
	at, err := time.ParseInLocation(time.DateTime, value, reportLocation)
	if err != nil {
		return time.Parse(time.RFC3339Nano, value)
	}
	return at, nil
}

// A version checksum protects the saved bytes. These invariants also apply
// before publication, on historical reads and to every workbook.
func validPeriodicData(d *types.ReportPeriodicData) bool {
	if d == nil || d.NewAssets < 0 || d.Fixed < 0 || d.NewVulns < 0 || len(d.TopItems) > 10 {
		return false
	}
	if d.ReadConsistency != "" && d.ReadConsistency != periodSnapshot && d.ReadConsistency != periodRechecked {
		return false
	}
	// Anchor at the saved cutoff, not today's date, so an in-progress month
	// remains a month-to-date version when opened after month end.
	cutoff, err := time.ParseInLocation(time.DateOnly, d.End, reportLocation)
	if err != nil {
		return false
	}
	w, err := reportPeriodRange(d.Period, d.End, cutoff)
	if err != nil || w.start.Format(time.DateOnly) != d.Start || w.end.AddDate(0, 0, -1).Format(time.DateOnly) != d.End {
		return false
	}
	if (d.PrevStart != "" || d.PrevEnd != "") && (d.PrevStart != w.prevStart.Format(time.DateOnly) || d.PrevEnd != w.prevEnd.AddDate(0, 0, -1).Format(time.DateOnly)) {
		return false
	}
	s := d.NewVulnsBySeverity
	left := d.NewVulns
	for _, n := range []int64{s.Critical, s.High, s.Medium, s.Low, s.Info, s.Unknown} {
		if n < 0 || n > left {
			return false
		}
		left -= n
	}
	if left != 0 {
		return false
	}
	for _, item := range d.TopItems {
		if item.RefType != "vul" {
			return false
		}
		switch item.Severity {
		case "critical":
			s.Critical--
		case "high":
			s.High--
		default:
			return false
		}
		if s.Critical < 0 || s.High < 0 {
			return false
		}
		at, err := periodicItemTime(item.CreateTime)
		if err != nil || at.Before(w.start) || !at.Before(w.end) {
			return false
		}
	}
	return true
}
