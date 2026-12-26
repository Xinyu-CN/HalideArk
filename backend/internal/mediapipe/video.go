package mediapipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"luminavault/backend/internal/domain"
)

type streamInfo struct {
	Type     string            `json:"codec_type"`
	Codec    string            `json:"codec_name"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	Average  string            `json:"avg_frame_rate"`
	Rate     string            `json:"r_frame_rate"`
	Duration string            `json:"duration"`
	Tags     map[string]string `json:"tags"`
	SideData []struct {
		Rotation *int `json:"rotation"`
	} `json:"side_data_list"`
	Disposition struct {
		Attached int `json:"attached_pic"`
	} `json:"disposition"`
}

type probeInfo struct {
	Streams []streamInfo `json:"streams"`
	Format  struct {
		Duration string            `json:"duration"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
}

func number(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func frameRate(s string) float64 {
	num, den, ok := strings.Cut(s, "/")
	if !ok {
		return number(num)
	}
	if d := number(den); d > 0 {
		return number(num) / d
	}
	return 0
}

func tagValue(maps []map[string]string, keys ...string) *string {
	for _, key := range keys {
		for _, tags := range maps {
			for name, value := range tags {
				if strings.EqualFold(name, key) && strings.TrimSpace(value) != "" {
					v := strings.TrimSpace(value)
					return &v
				}
			}
		}
	}
	return nil
}

func parseVideo(raw []byte, ext string) (*domain.VideoMetadata, error) {
	var info probeInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	for _, s := range info.Streams {
		if s.Type != "video" || s.Disposition.Attached != 0 {
			continue
		}
		meta := &domain.VideoMetadata{Width: s.Width, Height: s.Height, VideoCodec: s.Codec, FPS: frameRate(s.Average), MimeType: "video/mp4"}
		if err := json.Unmarshal(raw, &meta.RawMetadata); err != nil {
			return nil, err
		}
		tags := []map[string]string{info.Format.Tags, s.Tags}
		if brand := tagValue(tags, "major_brand"); strings.EqualFold(ext, ".mov") || (brand != nil && *brand == "qt") {
			meta.MimeType = "video/quicktime"
		}
		rotation, _ := strconv.Atoi(s.Tags["rotate"])
		for _, d := range s.SideData {
			if d.Rotation != nil {
				rotation = *d.Rotation
			}
		}
		if rotation%180 == 90 || rotation%180 == -90 {
			meta.Width, meta.Height = meta.Height, meta.Width
		}
		if meta.FPS <= 0 {
			meta.FPS = frameRate(s.Rate)
		}
		duration := number(info.Format.Duration)
		if duration <= 0 {
			duration = number(s.Duration)
		}
		meta.DurationMS = int(math.Round(1000 * max(0, duration)))
		meta.LiveContentID = tagValue(tags, "com.apple.quicktime.content.identifier")
		meta.CameraMake = tagValue(tags, "com.apple.quicktime.make", "make")
		meta.CameraModel = tagValue(tags, "com.apple.quicktime.model", "model")
		if date := tagValue(tags, "com.apple.quicktime.creationdate", "creation_time", "date"); date != nil {
			for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05"} {
				if t, err := time.Parse(layout, *date); err == nil {
					meta.CapturedAt = &t
					break
				}
			}
		}
		return meta, nil
	}
	return nil, errors.New("file has no video stream")
}

func (p *Processor) InspectVideo(ctx context.Context, filePath string) (*domain.VideoMetadata, error) {
	file, err := filepath.Abs(filePath)
	if err != nil {
		return nil, err
	}
	raw, err := exec.CommandContext(ctx, "ffprobe", "-v", "quiet", "-print_format", "json", "-show_format", "-show_streams", file).Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("ffprobe failed: %w", err)
	}
	return parseVideo(raw, filepath.Ext(file))
}

func (p *Processor) ExtractVideoPoster(ctx context.Context, filePath string) ([]byte, int, int, error) {
	file, err := filepath.Abs(filePath)
	if err != nil {
		return nil, 0, 0, err
	}
	// ffmpeg can exit successfully with empty stdout when seeking past EOF.
	for _, offset := range []string{"1", "0"} {
		var data []byte
		data, err = exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-y", "-i", file, "-ss", offset,
			"-map", "0:V:0", "-frames:v", "1", "-f", "image2pipe", "-vcodec", "png", "pipe:1").Output()
		if ctx.Err() != nil {
			return nil, 0, 0, ctx.Err()
		}
		if err != nil {
			continue
		}
		cfg, decodeErr := png.DecodeConfig(bytes.NewReader(data))
		if decodeErr == nil {
			return data, cfg.Width, cfg.Height, nil
		}
		err = decodeErr
	}
	return nil, 0, 0, fmt.Errorf("video poster extraction failed: %w", err)
}
