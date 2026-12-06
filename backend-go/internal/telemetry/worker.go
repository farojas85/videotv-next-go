package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

type ProgressEvent struct {
	ItemID        string
	PositionTicks int64
	Completed     bool
	IsPaused      bool
	PlaySessionID string
}

// WorkerPool processes Jellyfin telemetry asynchronously via goroutines so HTTP handlers never block.
type WorkerPool struct {
	ch     chan ProgressEvent
	client *http.Client
	url    string
	apiKey string
	wg     sync.WaitGroup
}

func NewWorkerPool(jellyfinURL, apiKey string, workers, bufferSize int) *WorkerPool {
	return &WorkerPool{
		ch:     make(chan ProgressEvent, bufferSize),
		client: &http.Client{Timeout: 4 * time.Second},
		url:    strings.TrimRight(jellyfinURL, "/"),
		apiKey: apiKey,
	}
}

func (w *WorkerPool) Start(ctx context.Context, workers int) {
	for i := 0; i < workers; i++ {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-w.ch:
					if !ok {
						return
					}
					w.send(ctx, ev)
				}
			}
		}()
	}
}

func (w *WorkerPool) Enqueue(ev ProgressEvent) bool {
	select {
	case w.ch <- ev:
		return true
	default:
		return false
	}
}

func (w *WorkerPool) Close() {
	close(w.ch)
	w.wg.Wait()
}

func (w *WorkerPool) send(parent context.Context, ev ProgressEvent) {
	if w.url == "" || w.apiKey == "" {
		return
	}
	endpoint := "/Sessions/Playing/Progress"
	payload := map[string]any{
		"ItemId":        ev.ItemID,
		"PositionTicks": ev.PositionTicks,
		"IsPaused":      ev.IsPaused,
	}
	if ev.Completed {
		endpoint = "/Sessions/Playing/Stopped"
		delete(payload, "IsPaused")
	}
	if ev.PlaySessionID != "" {
		payload["PlaySessionId"] = ev.PlaySessionID
	}

	body, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url+endpoint, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", `MediaBrowser Client="VideoTV-Go", Device="API", DeviceId="videotv-go-01", Version="1.0.0", Token="`+w.apiKey+`"`)

	resp, err := w.client.Do(req)
	if err != nil {
		log.Printf("[telemetry] jellyfin report error: %v", err)
		return
	}
	_ = resp.Body.Close()
}
