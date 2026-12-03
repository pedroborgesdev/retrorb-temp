package application

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/cache"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/ports"
)

const (
	maxProxiedImageBytes   = 5 << 20  // 5 MB for unresized raw pass-through
	maxUpstreamResizeBytes = 15 << 20 // 15 MB upper limit when downscaling large community scans
	thumbCacheTTL          = 30 * 24 * time.Hour
	imageFetchTimeout      = 15 * time.Second
	maxBatchImages         = 24
	batchImageWorkers      = 8
)

type cachedThumbResult struct {
	data        []byte
	contentType string
}

// ImageService validates remote image URLs, proxies safe image bytes via DNS-pinned hops,
// and optionally resizes and caches thumbnails locally on disk.
type ImageService struct {
	opener ports.DownloadOpener
	cache  ports.LocalCache
	sf     cache.SingleFlight[cachedThumbResult]
}

// NewImageService constructs an ImageService backed by a DNS-pinned DownloadOpener.
func NewImageService(opener ports.DownloadOpener) *ImageService {
	return &ImageService{opener: opener}
}

// WithCache attaches a persistent disk/SQLite local cache for resized thumbnails.
func (s *ImageService) WithCache(localCache ports.LocalCache) *ImageService {
	s.cache = localCache
	return s
}

type limitedReadCloser struct {
	reader io.Reader
	closer io.Closer
}

func (l *limitedReadCloser) Read(p []byte) (int, error) { return l.reader.Read(p) }
func (l *limitedReadCloser) Close() error              { return l.closer.Close() }

// FetchImage validates rawURL and streams raw image bytes via PinnedDownloader.
func (s *ImageService) FetchImage(ctx context.Context, rawURL string) (io.ReadCloser, string, error) {
	return s.FetchImageWithOptions(ctx, rawURL, ports.ImageFetchOptions{})
}

// FetchImageWithOptions validates rawURL, optionally serves or generates a disk-cached thumbnail
// at a bucketed width, and falls back gracefully if resizing/caching is unavailable.
func (s *ImageService) FetchImageWithOptions(
	ctx context.Context,
	rawURL string,
	opts ports.ImageFetchOptions,
) (io.ReadCloser, string, error) {
	bucketWidth := NormalizeThumbWidth(opts.Width)
	// Preserve streaming semantics when no resizing and no disk cache is requested.
	if bucketWidth == 0 && s.cache == nil {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			return nil, "", domain.BadRequest("URL de imagem inválida.")
		}
		normalized, err := netsec.NormalizeDownloadURL(trimmed)
		if err != nil {
			return nil, "", domain.BadRequest("URL de imagem inválida.")
		}
		return s.streamRawImage(ctx, normalized)
	}

	data, contentType, err := s.FetchImageBytes(ctx, rawURL, opts)
	if err != nil {
		return nil, "", err
	}
	return io.NopCloser(bytes.NewReader(data)), contentType, nil
}

// FetchImageBytes validates rawURL, serves from disk cache or coalesced SingleFlight upstream fetch,
// optionally resizes to a bucketed thumbnail width, and returns the resulting image bytes and MIME type.
func (s *ImageService) FetchImageBytes(
	ctx context.Context,
	rawURL string,
	opts ports.ImageFetchOptions,
) ([]byte, string, error) {
	normalized, cacheKey, bucketWidth, err := normalizeImageTarget(rawURL, opts.Width)
	if err != nil {
		return nil, "", err
	}

	if s.cache != nil {
		if path, ct, ok := s.cache.GetThumb(ctx, cacheKey); ok {
			if data, readErr := os.ReadFile(path); readErr == nil && len(data) > 0 {
				return data, ct, nil
			}
			// If evicted/removed concurrently, fall through to re-fetch.
		}
	}

	res, err := s.sf.Do(cacheKey, func() (cachedThumbResult, error) {
		// Re-check disk cache in case another in-flight caller populated it just before Do ran.
		if s.cache != nil {
			if path, ct, ok := s.cache.GetThumb(context.Background(), cacheKey); ok {
				if data, readErr := os.ReadFile(path); readErr == nil && len(data) > 0 {
					return cachedThumbResult{data: data, contentType: ct}, nil
				}
			}
		}

		fetchCtx, cancel := context.WithTimeout(context.Background(), imageFetchTimeout)
		defer cancel()

		maxBytes := int64(maxProxiedImageBytes)
		if bucketWidth > 0 {
			maxBytes = maxUpstreamResizeBytes
		}

		rc, ct, fetchErr := s.openValidatedImage(fetchCtx, normalized, maxBytes)
		if fetchErr != nil {
			return cachedThumbResult{}, fetchErr
		}
		rawBytes, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			return cachedThumbResult{}, domain.BadGateway("Não foi possível ler a imagem.", readErr)
		}
		if len(rawBytes) == 0 {
			return cachedThumbResult{}, domain.BadGateway("A imagem retornada está vazia.", nil)
		}

		outBytes, outCT := rawBytes, ct
		if bucketWidth > 0 {
			outBytes, outCT, _ = ResizeThumbnail(rawBytes, ct, bucketWidth, opts.Quality)
		}

		if s.cache != nil && len(outBytes) > 0 {
			_, _ = s.cache.PutThumb(context.Background(), cacheKey, outCT, outBytes, thumbCacheTTL)
		}
		return cachedThumbResult{data: outBytes, contentType: outCT}, nil
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, "", ctx.Err()
		}
		return nil, "", err
	}

	return res.data, res.contentType, nil
}

// FetchImageBatch serves disk-cached thumbnails immediately in input order, then fetches and resizes
// remaining items concurrently (up to batchImageWorkers), emitting each item as soon as it finishes.
func (s *ImageService) FetchImageBatch(
	ctx context.Context,
	items []ports.ImageBatchItem,
	emit func(ports.ImageBatchResult),
) error {
	if len(items) == 0 || len(items) > maxBatchImages {
		return domain.BadRequest(fmt.Sprintf("O lote deve conter entre 1 e %d imagens.", maxBatchImages))
	}

	var emitMu sync.Mutex
	safeEmit := func(res ports.ImageBatchResult) {
		if emit == nil {
			return
		}
		emitMu.Lock()
		emit(res)
		emitMu.Unlock()
	}

	misses := make([]ports.ImageBatchItem, 0, len(items))
	for _, item := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_, cacheKey, _, normErr := normalizeImageTarget(item.URL, item.Width)
		if normErr == nil && s.cache != nil {
			if path, ct, ok := s.cache.GetThumb(ctx, cacheKey); ok {
				if data, readErr := os.ReadFile(path); readErr == nil && len(data) > 0 {
					safeEmit(ports.ImageBatchResult{
						ID:          item.ID,
						ContentType: ct,
						Data:        base64.StdEncoding.EncodeToString(data),
					})
					continue
				}
			}
		}
		misses = append(misses, item)
	}

	if len(misses) == 0 {
		return nil
	}

	workers := batchImageWorkers
	if len(misses) < workers {
		workers = len(misses)
	}

	jobs := make(chan ports.ImageBatchItem, len(misses))
	for _, item := range misses {
		jobs <- item
	}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil {
					return
				}
				data, ct, err := s.FetchImageBytes(ctx, item.URL, ports.ImageFetchOptions{
					Width:   item.Width,
					Quality: item.Quality,
				})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					_, msg := domain.StatusFromError(err, "Não foi possível carregar a imagem.")
					safeEmit(ports.ImageBatchResult{
						ID:    item.ID,
						Error: msg,
					})
					continue
				}
				safeEmit(ports.ImageBatchResult{
					ID:          item.ID,
					ContentType: ct,
					Data:        base64.StdEncoding.EncodeToString(data),
				})
			}
		}()
	}
	wg.Wait()
	return ctx.Err()
}

func normalizeImageTarget(rawURL string, width int) (normalized string, cacheKey string, bucketWidth int, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", 0, domain.BadRequest("URL de imagem inválida.")
	}
	normalized, err = netsec.NormalizeDownloadURL(trimmed)
	if err != nil {
		return "", "", 0, domain.BadRequest("URL de imagem inválida.")
	}
	bucketWidth = NormalizeThumbWidth(width)
	if bucketWidth > 0 {
		cacheKey = fmt.Sprintf("%s|w=%d", normalized, bucketWidth)
	} else {
		cacheKey = normalized + "|raw"
	}
	return normalized, cacheKey, bucketWidth, nil
}

func (s *ImageService) streamRawImage(ctx context.Context, normalizedURL string) (io.ReadCloser, string, error) {
	rc, ct, err := s.openValidatedImage(ctx, normalizedURL, maxProxiedImageBytes)
	if err != nil {
		return nil, "", err
	}
	return rc, ct, nil
}

func (s *ImageService) openValidatedImage(
	ctx context.Context,
	normalizedURL string,
	maxBytes int64,
) (io.ReadCloser, string, error) {
	if s.opener == nil {
		return nil, "", domain.ServiceUnavailable("Cliente de imagem indisponível.", nil)
	}
	body, status, headers, err := s.opener.OpenPinned(ctx, normalizedURL, ports.OpenPinnedOptions{
		Method:    http.MethodGet,
		UserAgent: netsec.BrowserUserAgent,
	})
	if err != nil {
		return nil, "", err
	}
	if status < 200 || status >= 300 {
		_ = body.Close()
		return nil, "", domain.BadGateway("Não foi possível carregar a imagem.", nil)
	}

	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(headers.Get("Content-Type"), ";", 2)[0]))
	if !strings.HasPrefix(contentType, "image/") || contentType == "image/svg+xml" {
		_ = body.Close()
		return nil, "", domain.BadGateway("O servidor remoto não retornou uma imagem válida.", nil)
	}

	return &limitedReadCloser{
		reader: io.LimitReader(body, maxBytes),
		closer: body,
	}, contentType, nil
}
