package domain

import (
	"context"
	"io"
	"time"
)

// StorageObjectInfo describes metadata returned by Stat/HeadObject/AList fs/get.
type StorageObjectInfo struct {
	Path        string
	Size        int64
	ETag        string
	ModTime     time.Time
	ContentType string
	RawURL      string
	Exists      bool
}

// StorageDriver unifies local disk, S3-compatible object stores, and OpenList/AList/WebDAV.
type StorageDriver interface {
	Type() EndpointType
	Put(ctx context.Context, relPath string, r io.Reader, size int64, contentType string) error
	Open(ctx context.Context, relPath string) (io.ReadCloser, error)
	// OpenRange reads byte range [start, end] inclusive. If end < 0, reads through EOF.
	// Returns the stream and total object size if known (or -1 if unknown).
	OpenRange(ctx context.Context, relPath string, start, end int64) (io.ReadCloser, int64, error)
	Stat(ctx context.Context, relPath string) (*StorageObjectInfo, error)
	Delete(ctx context.Context, relPath string) error
	// PresignGet returns a short-lived direct download/stream URL when supported.
	PresignGet(ctx context.Context, relPath string, ttl time.Duration) (url string, supported bool, err error)
	// PublicURL returns a permanent CDN URL for public edge pools when configured.
	PublicURL(relPath string) (url string, supported bool)
	Ping(ctx context.Context) error
}

// ReadSeekDriver is an optional capability implemented by LocalDriver for zero-copy http.ServeContent.
type ReadSeekDriver interface {
	OpenReadSeeker(ctx context.Context, relPath string) (io.ReadSeekCloser, int64, error)
}

// StorageObjectEntry represents one file discovered during an in-place storage scan.
type StorageObjectEntry struct {
	RelPath string
	Size    int64
	ModTime time.Time
}

// ListableStorageDriver is implemented by drivers supporting recursive incremental directory listing.
type ListableStorageDriver interface {
	ListObjects(ctx context.Context, prefix string) ([]StorageObjectEntry, error)
}

// DriverBuilder constructs a StorageDriver from a StorageEndpoint record.
type DriverBuilder func(endpoint StorageEndpoint) (StorageDriver, error)

// HashLookup returns the known BLAKE3 hex hash for an existing relative path in storage.
type HashLookup func(ctx context.Context, relPath string) (blake3Hex string, found bool, err error)

// PathResolver preserves original relative paths and appends a 4-char BLAKE3 suffix only on collision.
type PathResolver interface {
	ResolvePath(ctx context.Context, driver StorageDriver, desiredRelPath string, contentBlake3 string, lookup HashLookup) (resolvedRelPath string, reused bool, err error)
	ResolvePairPath(ctx context.Context, driver StorageDriver, primaryRelPath string, primaryBlake3 string, motionRelPath string, motionBlake3 string, lookup HashLookup) (resolvedPrimary string, resolvedMotion string, err error)
}

// ReplicationTask describes an asynchronous copy of one component replica from a source endpoint to a target endpoint.
type ReplicationTask struct {
	AssetID        string
	ComponentType  ComponentType
	SourceEndpoint StorageEndpoint
	SourceRelPath  string
	TargetEndpoint StorageEndpoint
	TargetRelPath  string
	ExpectedBlake3 string
	ExpectedSize   int64
	ContentType    string
}

// ReplicationCallback reports replication completion to the persistence layer.
type ReplicationCallback func(ctx context.Context, task ReplicationTask, status ReplicaStatus, actualSize *int64, errMsg string) error

// ReplicationManager manages background asynchronous multi-replica copying.
type ReplicationManager interface {
	Enqueue(task ReplicationTask) error
	Start(ctx context.Context)
	Stop()
}

// ScrubReplicaTarget is a snapshot of a replica row passed to the scrubber.
type ScrubReplicaTarget struct {
	ReplicaID      string
	AssetID        string
	EndpointID     string
	ComponentType  ComponentType
	StorageRelPath string
	ExpectedBlake3 string
	ExpectedSize   int64
}

// ScrubUpdate is the outcome for a single scrubbed replica.
type ScrubUpdate struct {
	ReplicaID  string
	Status     ReplicaStatus
	ActualSize *int64
	DeepCheck  bool
	ErrMessage string
}

// ScrubOptions configures a light metadata or deep streaming BLAKE3 scrub pass.
type ScrubOptions struct {
	JobType     ScrubJobType
	EndpointID  *string
	SampleRate  float64
	Concurrency int
}

// ScrubResult summarizes a completed scrub pass.
type ScrubResult struct {
	TotalReplicas   int
	CheckedReplicas int
	HealthyCount    int
	AnomalyCount    int
	FailedCount     int
	Updates         []ScrubUpdate
}

// HealCandidate provides surviving replica metadata ordered by read priority.
type HealCandidate struct {
	Endpoint       StorageEndpoint
	StorageRelPath string
	ExpectedBlake3 string
	ExpectedSize   int64
}

// HealTarget pairs an anomalous replica with its destination endpoint and surviving candidates.
type HealTarget struct {
	ReplicaID      string
	AssetID        string
	ComponentType  ComponentType
	TargetEndpoint StorageEndpoint
	TargetRelPath  string
	ExpectedBlake3 string
	ExpectedSize   int64
	ContentType    string
	Candidates     []HealCandidate
}

// HealUpdate reports the outcome for a single healed replica.
type HealUpdate struct {
	ReplicaID  string
	Healed     bool
	NewStatus  ReplicaStatus
	ActualSize *int64
	SourceID   string
	ErrMessage string
}

// HealResult summarizes a completed cross-replica heal pass.
type HealResult struct {
	TotalTargets int
	HealedCount  int
	FailedCount  int
	Updates      []HealUpdate
}

// Scrubber performs dual-layer integrity verification and streaming cross-replica healing.
type Scrubber interface {
	RunScrub(ctx context.Context, opts ScrubOptions, targets []ScrubReplicaTarget, endpoints map[string]StorageEndpoint) (*ScrubResult, error)
	HealReplicas(ctx context.Context, targets []HealTarget) (*HealResult, error)
}
