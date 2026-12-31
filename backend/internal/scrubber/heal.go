package scrubber

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"luminavault/backend/internal/domain"
)

// HealReplicas stages one replica at a time to bound temporary disk use.
func (s *Scrubber) HealReplicas(ctx context.Context, targets []domain.HealTarget) (*domain.HealResult, error) {
	result := &domain.HealResult{TotalTargets: len(targets)}
	buf := make([]byte, bufferSize)
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		u := domain.HealUpdate{ReplicaID: target.ReplicaID, NewStatus: domain.ReplicaStatusFailed}
		if err := s.heal(ctx, target, &u, buf); err != nil {
			u.ErrMessage = err.Error()
			result.FailedCount++
		} else {
			u.Healed = true
			u.NewStatus = domain.ReplicaStatusHealthy
			result.HealedCount++
		}
		result.Updates = append(result.Updates, u)
	}
	return result, ctx.Err()
}

func (s *Scrubber) heal(ctx context.Context, t domain.HealTarget, u *domain.HealUpdate, buf []byte) error {
	dst, err := s.build(t.TargetEndpoint)
	if err != nil {
		return err
	}
	candidates := slices.Clone(t.Candidates)
	slices.SortStableFunc(candidates, func(a, b domain.HealCandidate) int {
		return cmp.Compare(a.Endpoint.ReadPriority, b.Endpoint.ReadPriority)
	})
	lastErr := errors.New("no surviving replica")
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Endpoint.ID != "" && c.Endpoint.ID == t.TargetEndpoint.ID {
			continue
		}
		stage, err := s.stage(ctx, c, t, buf)
		if err != nil {
			lastErr = err
			continue
		}
		defer os.Remove(stage.Name())
		defer stage.Close()
		u.SourceID = c.Endpoint.ID
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := dst.Put(ctx, t.TargetRelPath, stage, t.ExpectedSize, t.ContentType); err != nil {
			return err
		}
		info, err := dst.Stat(ctx, t.TargetRelPath)
		if missing(err) || (err == nil && !info.Exists) {
			u.NewStatus = domain.ReplicaStatusMissing
			return errors.New("healed replica is missing")
		}
		if err != nil {
			return err
		}
		u.ActualSize = &info.Size
		if info.Size != t.ExpectedSize {
			u.NewStatus = domain.ReplicaStatusSizeMismatch
			return errors.New("healed replica size mismatch")
		}
		return nil
	}
	return lastErr
}

// Verify against the target's original metadata, regardless of what a
// candidate currently advertises. No destination write precedes this check.
func (s *Scrubber) stage(ctx context.Context, c domain.HealCandidate, t domain.HealTarget, buf []byte) (*os.File, error) {
	src, err := s.build(c.Endpoint)
	if err != nil {
		return nil, err
	}
	if s.tempDir != "" {
		_ = os.MkdirAll(s.tempDir, 0o700)
	}
	f, err := os.CreateTemp(s.tempDir, "lumina-heal-*")
	if err != nil {
		return nil, err
	}
	n, sum, err := readAndHash(ctx, src, c.StorageRelPath, f, t.ExpectedSize, buf)
	if err == nil {
		switch {
		case n != t.ExpectedSize:
			err = errors.New("source replica size mismatch")
		case !strings.EqualFold(sum, t.ExpectedBlake3):
			err = errors.New("source replica BLAKE3 mismatch")
		default:
			_, err = f.Seek(0, io.SeekStart)
		}
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}
