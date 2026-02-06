package store

import (
	"container/heap"
	"context"
	"sync"
	"sync/atomic"
)

// MemoryStore implements the Store interface using in-memory data structures.
type MemoryStore struct {
	apps   sync.Map
	heap   *minHeap
	heapMu sync.Mutex
}

// appData holds the state for a single app.
type appData struct {
	clientID   string
	usageCount atomic.Int64
	rateLimit  atomic.Pointer[RateLimitInfo]
	heapIndex  int // Index in the min-heap
}

// NewMemoryStore creates a new in-memory store.
func NewMemoryStore() *MemoryStore {
	h := &minHeap{}
	heap.Init(h)
	return &MemoryStore{
		heap: h,
	}
}

// RegisterApp adds an app to the store.
func (m *MemoryStore) RegisterApp(ctx context.Context, clientID string) error {
	data := &appData{
		clientID:  clientID,
		heapIndex: -1,
	}
	data.rateLimit.Store(&RateLimitInfo{})

	// Only add if not already present
	if _, loaded := m.apps.LoadOrStore(clientID, data); loaded {
		return nil
	}

	m.heapMu.Lock()
	heap.Push(m.heap, data)
	m.heapMu.Unlock()

	return nil
}

// GetAppStats returns usage statistics for an app.
func (m *MemoryStore) GetAppStats(ctx context.Context, clientID string) (*AppStats, error) {
	value, ok := m.apps.Load(clientID)
	if !ok {
		return nil, ErrAppNotFound
	}

	data := value.(*appData)
	rl := data.rateLimit.Load()

	return &AppStats{
		ClientID:  clientID,
		RateLimit: *rl,
	}, nil
}

// IncrementUsage atomically increments the usage count.
func (m *MemoryStore) IncrementUsage(ctx context.Context, clientID string) (int64, error) {
	value, ok := m.apps.Load(clientID)
	if !ok {
		return 0, ErrAppNotFound
	}

	data := value.(*appData)
	newCount := data.usageCount.Add(1)

	return newCount, nil
}

// UpdateRateLimit updates rate limit info for an app.
func (m *MemoryStore) UpdateRateLimit(ctx context.Context, clientID string, info RateLimitInfo) error {
	value, ok := m.apps.Load(clientID)
	if !ok {
		return ErrAppNotFound
	}

	data := value.(*appData)
	data.rateLimit.Store(&info)

	// Update heap position since rate limit Used is the selection criteria
	m.heapMu.Lock()
	if data.heapIndex >= 0 {
		heap.Fix(m.heap, data.heapIndex)
	}
	m.heapMu.Unlock()

	return nil
}

// GetLeastUsedApp returns the client ID with the lowest rate limit Used value.
func (m *MemoryStore) GetLeastUsedApp(ctx context.Context) (string, error) {
	m.heapMu.Lock()
	defer m.heapMu.Unlock()

	if m.heap.Len() == 0 {
		return "", ErrNoApps
	}

	// Peek at the minimum element without removing it
	data := (*m.heap)[0]
	return data.clientID, nil
}

// GetAllStats returns stats for all apps.
func (m *MemoryStore) GetAllStats(ctx context.Context) ([]AppStats, error) {
	var stats []AppStats

	m.apps.Range(func(key, value any) bool {
		data := value.(*appData)
		rl := data.rateLimit.Load()

		stats = append(stats, AppStats{
			ClientID:  data.clientID,
			RateLimit: *rl,
		})
		return true
	})

	return stats, nil
}

// Close closes the store (no-op for memory store).
func (m *MemoryStore) Close() error {
	return nil
}

// minHeap implements heap.Interface for app selection.
// https://pkg.go.dev/container/heap
type minHeap []*appData

func (h minHeap) Len() int { return len(h) }

func (h minHeap) Less(i, j int) bool {
	// Compare by rate limit Used - select the app with lowest API usage in current window
	iRL := h[i].rateLimit.Load()
	jRL := h[j].rateLimit.Load()
	return iRL.Used < jRL.Used
}

func (h minHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *minHeap) Push(x any) {
	n := len(*h)
	data := x.(*appData)
	data.heapIndex = n
	*h = append(*h, data)
}

func (h *minHeap) Pop() any {
	old := *h
	n := len(old)
	data := old[n-1]
	old[n-1] = nil
	data.heapIndex = -1
	*h = old[0 : n-1]
	return data
}
