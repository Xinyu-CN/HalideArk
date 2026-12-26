package mediapipe

import (
	"path"
	"strings"

	"luminavault/backend/internal/domain"
)

type Pairer struct{}

func NewLivePhotoPairer() *Pairer { return &Pairer{} }

var _ domain.LivePhotoPairer = Pairer{}

func contentKey(id string) string {
	id = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(id)), "urn:uuid:")
	return strings.Trim(id, "{}")
}

func stemKey(c domain.LivePhotoCandidate) string {
	rel := path.Clean(strings.ToLower(strings.ReplaceAll(c.RelPath, "\\", "/")))
	name := strings.ToLower(c.Filename)
	if name == "" {
		name = path.Base(rel)
	}
	if path.Base(rel) == name {
		rel = path.Dir(rel)
	}
	ext := path.Ext(name)
	switch ext {
	case ".mov", ".mp4":
		if !c.IsVideo || c.DurationMS <= 0 {
			return ""
		}
	case ".heic", ".heif", ".jpg", ".jpeg", ".png", ".dng":
		if c.IsVideo {
			return ""
		}
	default:
		return ""
	}
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		return ""
	}
	return rel + "\x00" + stem
}

// Complete each stronger rule across the entire batch before permitting
// weaker matches. Queues preserve input order when keys are duplicated.
func (Pairer) PairCandidates(candidates []domain.LivePhotoCandidate) (pairs []domain.LivePhotoPair, unpaired []domain.LivePhotoCandidate) {
	used := make([]bool, len(candidates))
	rules := []struct {
		name string
		key  func(domain.LivePhotoCandidate) string
	}{
		{"EXPLICIT_KEY", func(c domain.LivePhotoCandidate) string { return c.ExplicitKey }},
		{"CONTENT_ID", func(c domain.LivePhotoCandidate) string { return contentKey(c.LiveContentID) }},
		{"STEM_DURATION", stemKey},
	}
	for _, rule := range rules {
		videos := make(map[string][]int)
		for i, c := range candidates {
			if !used[i] && c.IsVideo && c.DurationMS <= 5000 {
				if key := rule.key(c); strings.TrimSpace(key) != "" {
					videos[key] = append(videos[key], i)
				}
			}
		}
		for i, c := range candidates {
			if used[i] || c.IsVideo {
				continue
			}
			key := rule.key(c)
			if queue := videos[key]; len(queue) > 0 {
				j := queue[0]
				used[i], used[j] = true, true
				videos[key] = queue[1:]
				pairs = append(pairs, domain.LivePhotoPair{PhotoKey: c.Key, MotionKey: candidates[j].Key, MatchRule: rule.name})
			}
		}
	}
	for i, c := range candidates {
		if !used[i] {
			unpaired = append(unpaired, c)
		}
	}
	return pairs, unpaired
}
