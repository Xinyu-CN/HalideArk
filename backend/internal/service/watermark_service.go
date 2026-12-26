package service

import (
	"context"
	"strings"

	"luminavault/backend/internal/domain"
)

// WatermarkTraceResult holds extraction details joined with share metadata and access history.
type WatermarkTraceResult struct {
	Found            bool                    `json:"found"`
	ShareCode        *string                 `json:"share_code,omitempty"`
	Confidence       float64                 `json:"confidence"`
	Method           string                  `json:"method"`
	CorrectedSymbols int                     `json:"corrected_symbols"`
	OffsetX          int                     `json:"offset_x"`
	OffsetY          int                     `json:"offset_y"`
	Scale            float64                 `json:"scale"`
	ShareLink        *domain.ShareLink       `json:"share_link,omitempty"`
	AccessLogs       []domain.ShareAccessLog `json:"access_logs,omitempty"`
}

// WatermarkService extracts blind watermarks and joins results against share traceability records.
type WatermarkService struct {
	store       Store
	watermarker domain.BlindWatermarker
}

// NewWatermarkService constructs a WatermarkService.
func NewWatermarkService(store Store, watermarker domain.BlindWatermarker) *WatermarkService {
	return &WatermarkService{store: store, watermarker: watermarker}
}

// ExtractAndTrace runs blind watermark extraction and logs a TRACE_HIT when matched to a share link.
func (s *WatermarkService) ExtractAndTrace(ctx context.Context, data []byte, ipAddress, userAgent string) (*WatermarkTraceResult, error) {
	if len(data) == 0 {
		return nil, domain.ErrBadRequest
	}
	if s.watermarker == nil {
		return nil, domain.ErrPayloadInvalid
	}
	res, err := s.watermarker.ExtractBytes(data)
	if err != nil {
		return nil, err
	}
	out := &WatermarkTraceResult{
		Found:            res != nil && res.Found,
		Confidence:       0,
		Method:           "",
		CorrectedSymbols: 0,
		AccessLogs:       []domain.ShareAccessLog{},
	}
	if res == nil {
		return out, nil
	}
	out.Confidence = res.Confidence
	out.Method = res.Method
	out.CorrectedSymbols = res.CorrectedSymbols
	out.OffsetX = res.OffsetX
	out.OffsetY = res.OffsetY
	out.Scale = res.Scale
	code := strings.TrimSpace(res.ShareCode)
	if !res.Found || code == "" {
		return out, nil
	}
	out.ShareCode = &code
	sh, err := s.store.GetShareByCode(ctx, code)
	if err != nil {
		return out, nil
	}
	_ = s.store.AppendShareAccessLog(ctx, domain.ShareAccessLog{
		ShareID:   sh.ID,
		Action:    "TRACE_HIT",
		IPAddress: ipAddress,
		UserAgent: userAgent,
	})
	logs, err := s.store.ListShareAccessLogs(ctx, sh.ID, 50)
	if err == nil {
		out.AccessLogs = logs
	}
	out.ShareLink = sh
	return out, nil
}
