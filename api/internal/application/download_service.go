package application

import (
	"context"
	"errors"
	"fmt"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/htmlutil"
	"retromancy/api/internal/infrastructure/netsec"
	"retromancy/api/internal/ports"
)

// DownloadService resolves file download targets and opens safe pinned streams.
type DownloadService struct {
	registry ports.ProviderRegistry
	opener   ports.DownloadOpener
}

// NewDownloadService constructs a DownloadService with injected registry and downloader.
func NewDownloadService(registry ports.ProviderRegistry, opener ports.DownloadOpener) *DownloadService {
	return &DownloadService{
		registry: registry,
		opener:   opener,
	}
}

// ResolveTarget validates parameters, resolves the provider download URL/method, and returns HTTP metadata for download engines.
func (s *DownloadService) ResolveTarget(
	ctx context.Context,
	source, gameURL string,
	fileIndex int,
	expectedFilename *string,
) (domain.ResolvedDownloadTarget, error) {
	prov, ok := s.registry.Get(source)
	if !ok {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("Fonte inválida.")
	}
	if !htmlutil.ValidateGameURL(gameURL, prov.Domain()) {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("URL inválida para esta fonte.")
	}
	if fileIndex < 0 {
		return domain.ResolvedDownloadTarget{}, domain.BadRequest("Arquivo inválido.")
	}

	selected, err := s.selectProviderDownload(ctx, prov, gameURL, fileIndex, expectedFilename)
	if err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return domain.ResolvedDownloadTarget{}, err
		}
		return domain.ResolvedDownloadTarget{}, domain.BadGateway(
			fmt.Sprintf("Não foi possível preparar este download em %s.", prov.Label()),
			err,
		)
	}

	referer := selected.Referer
	if referer == "" {
		referer = gameURL
	}
	var allowedHosts []string
	if policy, ok := prov.(ports.DownloadHostPolicyProvider); ok {
		allowedHosts = policy.AllowedDownloadHosts()
	}

	return domain.ResolvedDownloadTarget{
		URL:          selected.URL,
		Filename:     selected.Filename,
		Referer:      referer,
		Method:       selected.Method,
		FormData:     selected.FormData,
		AllowedHosts: allowedHosts,
		MediaType:    selected.MediaType,
		Size:         selected.Size,
	}, nil
}

// OpenDownload validates parameters, resolves the provider file, and opens a DNS-pinned remote stream.
func (s *DownloadService) OpenDownload(
	ctx context.Context,
	source, gameURL string,
	fileIndex int,
	expectedFilename *string,
	rangeHeader string,
) (domain.DownloadStream, error) {
	rangeStart, err := netsec.ParseRangeStart(rangeHeader)
	if err != nil {
		return domain.DownloadStream{}, err
	}

	target, err := s.ResolveTarget(ctx, source, gameURL, fileIndex, expectedFilename)
	if err != nil {
		return domain.DownloadStream{}, err
	}

	body, status, headers, err := s.opener.OpenPinned(ctx, target.URL, ports.OpenPinnedOptions{
		Referer:      target.Referer,
		Method:       target.Method,
		FormData:     target.FormData,
		RangeStart:   rangeStart,
		UserAgent:    netsec.BrowserUserAgent,
		AllowedHosts: target.AllowedHosts,
	})
	if err != nil {
		prov, _ := s.registry.Get(source)
		label := source
		if prov != nil {
			label = prov.Label()
		}
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return domain.DownloadStream{}, err
		}
		return domain.DownloadStream{}, domain.BadGateway(
			fmt.Sprintf("Não foi possível preparar este download em %s.", label),
			err,
		)
	}

	return domain.DownloadStream{
		Filename: target.Filename,
		Status:   status,
		Headers:  headers,
		Body:     body,
	}, nil
}

func (s *DownloadService) selectProviderDownload(
	ctx context.Context,
	prov ports.Provider,
	gameURL string,
	fileIndex int,
	expectedFilename *string,
) (domain.ProviderDownload, error) {
	if custom, ok := prov.(ports.CustomDownloadResolver); ok {
		return custom.ResolveDownload(ctx, gameURL, fileIndex, expectedFilename)
	}

	details, err := prov.Details(ctx, gameURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	if fileIndex < 0 || fileIndex >= len(details.Downloads) {
		return domain.ProviderDownload{}, domain.NotFound("Arquivo indisponível.")
	}
	raw := details.Downloads[fileIndex]
	if raw.DownloadURL == nil {
		return domain.ProviderDownload{}, domain.NotFound("Arquivo indisponível.")
	}
	normalizedURL, err := netsec.NormalizeDownloadURL(*raw.DownloadURL)
	if err != nil {
		return domain.ProviderDownload{}, err
	}
	rawFilename := netsec.SanitizeFilename(raw.Filename, "download.zip")
	filename := netsec.ResolveDownloadFilename(raw.Filename, &normalizedURL)
	if expectedFilename != nil {
		expectedClean := netsec.SanitizeFilename(expectedFilename, "download.zip")
		if expectedClean != filename && expectedClean != rawFilename {
			return domain.ProviderDownload{}, domain.Conflict("A lista de arquivos mudou. Recarregue a página do jogo.")
		}
	}

	return domain.ProviderDownload{
		URL:       normalizedURL,
		Filename:  filename,
		MediaType: raw.Type,
		Size:      raw.Size,
		Method:    "GET",
	}, nil
}
