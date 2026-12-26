package domain

import "image"

// WatermarkExtractResult holds the result of blind frequency-domain extraction without the original image.
type WatermarkExtractResult struct {
	Found            bool    `json:"found"`
	ShareCode        string  `json:"share_code"`
	Confidence       float64 `json:"confidence"`
	Method           string  `json:"method"`
	CorrectedSymbols int     `json:"corrected_symbols"`
	OffsetX          int     `json:"offset_x"`
	OffsetY          int     `json:"offset_y"`
	Scale            float64 `json:"scale"`
}

// BlindWatermarker embeds and blindly extracts Reed-Solomon protected DWT-DCT watermarks.
type BlindWatermarker interface {
	Embed(img image.Image, shareCode string) (watermarked image.Image, psnrDB float64, err error)
	EmbedBytes(data []byte, shareCode string, format string, quality int) (output []byte, psnrDB float64, err error)
	Extract(img image.Image) (*WatermarkExtractResult, error)
	ExtractBytes(data []byte) (*WatermarkExtractResult, error)
}
