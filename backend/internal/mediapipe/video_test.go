package mediapipe

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"luminavault/backend/internal/domain"
)

func TestVideoAndShortPoster(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "live clip.mov")
	// A clip shorter than the usual one-second poster offset exercises
	// ffmpeg's successful-exit-but-no-frame case.
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=24:duration=0.5",
		"-c:v", "mpeg4", "-pix_fmt", "yuv420p", "-movflags", "use_metadata_tags",
		"-metadata", "com.apple.quicktime.content.identifier="+liveUUID,
		"-metadata", "com.apple.quicktime.make=Apple", "-metadata", "com.apple.quicktime.model=Test Camera",
		"-metadata", "com.apple.quicktime.creationdate=2025-03-02T12:34:56+0800", file)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("creating MOV: %v: %s", err, log)
	}
	p := New()
	m, err := p.InspectVideo(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	if m.Width != 320 || m.Height != 180 || m.FPS != 24 || m.DurationMS != 500 || m.VideoCodec != "mpeg4" || m.MimeType != "video/quicktime" ||
		m.LiveContentID == nil || *m.LiveContentID != liveUUID || m.CameraMake == nil || *m.CameraMake != "Apple" || m.CameraModel == nil || *m.CameraModel != "Test Camera" ||
		m.CapturedAt == nil || m.CapturedAt.Format(time.RFC3339) != "2025-03-02T12:34:56+08:00" || m.RawMetadata["streams"] == nil {
		t.Fatalf("unexpected probe metadata %+v", m)
	}
	frame, w, h, err := p.ExtractVideoPoster(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(frame))
	if err != nil || w != 320 || h != 180 || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		t.Fatalf("invalid poster %dx%d: %v", w, h, err)
	}
}

func TestProbeRotationAndRate(t *testing.T) {
	for _, rotation := range []string{`"side_data_list":[{"rotation":-90}]`, `"tags":{"rotate":"90"}`} {
		probe := `{"streams":[{"codec_type":"video","disposition":{"attached_pic":1}},{"codec_type":"video","width":1920,"height":1080,"avg_frame_rate":"0/0","r_frame_rate":"30000/1001","duration":"3.025",` + rotation + `}]}`
		m, err := parseVideo([]byte(probe), ".mp4")
		if err != nil || m.MimeType != "video/mp4" || m.Width != 1080 || m.Height != 1920 || math.Abs(m.FPS-30000.0/1001) > .001 || m.DurationMS != 3025 {
			t.Fatalf("rotation/rate: %+v, %v", m, err)
		}
	}
}

func TestPairCandidates(t *testing.T) {
	input := []domain.LivePhotoCandidate{
		{Key: "stem", RelPath: "Albums/Day/a.HEIC", Filename: "a.HEIC"},
		{Key: "content", RelPath: "Albums/Day/p.jpg", Filename: "p.jpg", LiveContentID: liveUUID},
		{Key: "explicit", Filename: "still.png", ExplicitKey: "batch-pair"},
		{Key: "long", Filename: "p.mov", RelPath: "Albums/Day/p.mov", IsVideo: true, DurationMS: 10000, LiveContentID: liveUUID},
		// These also match weaker rules. Each may only be consumed once.
		{Key: "explicit-video", Filename: "x.mov", IsVideo: true, ExplicitKey: "batch-pair", LiveContentID: liveUUID},
		{Key: "content-video", Filename: "A.MOV", RelPath: "albums/day/A.MOV", IsVideo: true, DurationMS: 3000, LiveContentID: " {" + strings.ToLower(liveUUID) + "} "},
		{Key: "stem-video", Filename: "A.MP4", RelPath: "ALBUMS\\day\\A.MP4", DurationMS: 5000, IsVideo: true},
		{Key: "standalone", Filename: "movie.jpg"},
		{Key: "ten", Filename: "movie.mov", IsVideo: true, DurationMS: 10000},
		{Key: "unknown", Filename: "movie.mp4", IsVideo: true},
		{Key: "other-dir", Filename: "movie.mov", RelPath: "elsewhere/movie.mov", IsVideo: true, DurationMS: 1000},
		{Key: "other-ext", Filename: "movie.avi", IsVideo: true, DurationMS: 1000},
	}
	want := []domain.LivePhotoPair{
		{PhotoKey: "explicit", MotionKey: "explicit-video", MatchRule: "EXPLICIT_KEY"},
		{PhotoKey: "content", MotionKey: "content-video", MatchRule: "CONTENT_ID"},
		{PhotoKey: "stem", MotionKey: "stem-video", MatchRule: "STEM_DURATION"},
	}
	pairs, left := NewLivePhotoPairer().PairCandidates(input)
	if !reflect.DeepEqual(pairs, want) || !reflect.DeepEqual(left, append([]domain.LivePhotoCandidate{input[3]}, input[7:]...)) {
		t.Fatalf("incorrect pairing %+v, remaining %+v", pairs, left)
	}
}
