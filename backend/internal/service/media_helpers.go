package service

import (
	"strings"

	"luminavault/backend/internal/domain"
)

// PublicEdgeThumbKey returns the deterministic content-addressed Public Edge key for a thumbnail.
func PublicEdgeThumbKey(blake3Hex string) string {
	return "public/thumbs/" + strings.ToLower(strings.TrimSpace(blake3Hex)) + ".webp"
}

// PublicEdgePreviewKey returns the deterministic content-addressed Public Edge key for a preview image.
func PublicEdgePreviewKey(blake3Hex string) string {
	return "public/previews/" + strings.ToLower(strings.TrimSpace(blake3Hex)) + ".webp"
}

// ApplyVideoMetadata copies non-empty ffprobe fields onto an asset record.
func ApplyVideoMetadata(asset *domain.Asset, vm *domain.VideoMetadata) {
	if asset == nil || vm == nil {
		return
	}
	asset.Width = vm.Width
	asset.Height = vm.Height
	if vm.DurationMS > 0 {
		d := vm.DurationMS
		asset.DurationMS = &d
	}
	if vm.VideoCodec != "" {
		vc := vm.VideoCodec
		asset.VideoCodec = &vc
	}
	if vm.FPS > 0 {
		fps := vm.FPS
		asset.FPS = &fps
	}
	if vm.MimeType != "" {
		asset.MimeType = vm.MimeType
	}
	asset.CapturedAt = vm.CapturedAt
	asset.CameraMake = vm.CameraMake
	asset.CameraModel = vm.CameraModel
	asset.LiveContentID = vm.LiveContentID
	if vm.RawMetadata != nil {
		asset.ExifRaw = vm.RawMetadata
	}
}

// ApplyPhotoMetadata copies non-empty EXIF and dimension fields onto an asset record.
func ApplyPhotoMetadata(asset *domain.Asset, pm *domain.PhotoMetadata) {
	if asset == nil || pm == nil {
		return
	}
	asset.Width = pm.Width
	asset.Height = pm.Height
	if pm.MimeType != "" {
		asset.MimeType = pm.MimeType
	}
	asset.CapturedAt = pm.CapturedAt
	asset.CameraMake = pm.CameraMake
	asset.CameraModel = pm.CameraModel
	asset.LensModel = pm.LensModel
	asset.FocalLengthMM = pm.FocalLengthMM
	asset.Aperture = pm.Aperture
	asset.ShutterSpeed = pm.ShutterSpeed
	asset.ShutterSeconds = pm.ShutterSeconds
	asset.ISO = pm.ISO
	asset.GPSLat = pm.GPSLat
	asset.GPSLon = pm.GPSLon
	asset.LiveContentID = pm.LiveContentID
	if pm.ExifRaw != nil {
		asset.ExifRaw = pm.ExifRaw
	}
}
