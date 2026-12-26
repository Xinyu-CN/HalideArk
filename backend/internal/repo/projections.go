package repo

import (
	"fmt"
	"net/url"

	"luminavault/backend/internal/domain"
)

// PublicAssetOptions controls how safe public URLs and flags are projected onto a PublicAsset.
type PublicAssetOptions struct {
	ThumbURL       string
	MediaURL       string
	LiveVideoURL   string
	DownloadURL    string
	AllowOriginal  bool
	AllowDownload  bool
	FolderRelative *string
}

// ToPublicAsset builds a public-safe view strictly omitting gps_lat, gps_lon, exif_raw,
// and any camera or lens serial numbers.
func ToPublicAsset(a domain.Asset, opts PublicAssetOptions) domain.PublicAsset {
	folderPath := a.FolderPath
	if opts.FolderRelative != nil {
		folderPath = opts.FolderRelative
	}
	out := domain.PublicAsset{
		ID:               a.ID,
		FolderPath:       folderPath,
		MediaType:        a.MediaType,
		OriginalFilename: a.OriginalFilename,
		Width:            a.Width,
		Height:           a.Height,
		DurationMS:       a.DurationMS,
		VideoCodec:       a.VideoCodec,
		FPS:              a.FPS,
		ThumbHash:        a.ThumbHash,
		Title:            a.Title,
		CapturedAt:       a.CapturedAt,
		CameraMake:       a.CameraMake,
		CameraModel:      a.CameraModel,
		LensModel:        a.LensModel,
		FocalLengthMM:    a.FocalLengthMM,
		Aperture:         a.Aperture,
		ShutterSpeed:     a.ShutterSpeed,
		ISO:              a.ISO,
		FileSize:         a.FileSize,
		ThumbURL:         opts.ThumbURL,
		MediaURL:         opts.MediaURL,
		AllowOriginal:    opts.AllowOriginal,
		AllowDownload:    opts.AllowDownload,
	}
	if a.MediaType == domain.MediaTypeLivePhoto && opts.LiveVideoURL != "" {
		u := opts.LiveVideoURL
		out.LiveVideoURL = &u
	}
	if opts.AllowDownload && opts.DownloadURL != "" {
		u := opts.DownloadURL
		out.DownloadURL = &u
	}
	return out
}

// PublicGalleryAssetProjection projects an asset for the public gallery endpoints.
func PublicGalleryAssetProjection(a domain.Asset, albumSlug string, allowOriginal bool) domain.PublicAsset {
	base := fmt.Sprintf("/api/v1/public/assets/%s", url.PathEscape(a.ID))
	mediaURL := base + "/media"
	liveURL := ""
	if a.MediaType == domain.MediaTypeLivePhoto {
		liveURL = base + "/media?component=LIVE_VIDEO"
	}
	downloadURL := ""
	if allowOriginal {
		downloadURL = base + "/media?download=true"
	}
	if albumSlug != "" {
		q := "album=" + url.QueryEscape(albumSlug)
		mediaURL += "?" + q
		if liveURL != "" {
			liveURL += "&" + q
		}
		if downloadURL != "" {
			downloadURL += "&" + q
		}
	}
	return ToPublicAsset(a, PublicAssetOptions{
		ThumbURL:      base + "/thumb",
		MediaURL:      mediaURL,
		LiveVideoURL:  liveURL,
		DownloadURL:   downloadURL,
		AllowOriginal: allowOriginal,
		AllowDownload: allowOriginal,
	})
}

// PublicShareAssetProjection projects an asset for a public share link endpoint.
func PublicShareAssetProjection(a domain.Asset, token string, allowOriginal, allowDownload bool, folderRel *string) domain.PublicAsset {
	base := fmt.Sprintf("/api/v1/public/shares/%s/assets/%s", url.PathEscape(token), url.PathEscape(a.ID))
	liveURL := ""
	if a.MediaType == domain.MediaTypeLivePhoto {
		liveURL = base + "/media?component=LIVE_VIDEO"
	}
	downloadURL := ""
	if allowDownload {
		downloadURL = base + "/media?download=true"
	}
	return ToPublicAsset(a, PublicAssetOptions{
		ThumbURL:       base + "/thumb",
		MediaURL:       base + "/media",
		LiveVideoURL:   liveURL,
		DownloadURL:    downloadURL,
		AllowOriginal:  allowOriginal,
		AllowDownload:  allowDownload,
		FolderRelative: folderRel,
	})
}
