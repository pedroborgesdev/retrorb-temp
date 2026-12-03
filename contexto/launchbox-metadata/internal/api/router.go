package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"launchbox-metadata/internal/db"
	"launchbox-metadata/internal/importer"
	"launchbox-metadata/internal/search"
)

// NewRouter builds the Gin HTTP engine exposing all LaunchBox metadata exploration endpoints.
func NewRouter(svc *search.Service, imp *importer.Importer) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	api := r.Group("/api")

	api.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	api.GET("/games", func(c *gin.Context) {
		params, err := parseSearchParams(c)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		resp, err := svc.Search(c.Request.Context(), params)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	api.GET("/games/:id", func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid database_id"})
			return
		}
		game, err := svc.GetGame(c.Request.Context(), id)
		if errors.Is(err, search.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "game not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, game)
	})

	api.GET("/games/:id/images", func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid database_id"})
			return
		}
		imgs, err := svc.GetGameImages(c.Request.Context(), id, c.Query("type"), c.Query("region"))
		if errors.Is(err, search.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "game not found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, imgs)
	})

	api.GET("/platforms", func(c *gin.Context) {
		platforms, err := svc.ListPlatforms(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"total": len(platforms), "platforms": platforms})
	})

	api.GET("/genres", func(c *gin.Context) {
		genres, err := svc.ListGenres(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"total": len(genres), "genres": genres})
	})

	api.GET("/filters", func(c *gin.Context) {
		filters, err := svc.GetFilters(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, filters)
	})

	api.GET("/stats", func(c *gin.Context) {
		stats, err := svc.GetStats(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, stats)
	})

	api.POST("/metadata/refresh", func(c *gin.Context) {
		if imp == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "importer not configured"})
			return
		}
		forceDownload := true
		if raw := strings.TrimSpace(c.Query("download")); raw != "" {
			parsed, err := strconv.ParseBool(raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid download boolean"})
				return
			}
			forceDownload = parsed
		}

		res, err := imp.Refresh(context.Background(), forceDownload)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		newConn, err := openReadDB(imp.DBPath())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		svc.SwapDB(newConn)
		c.JSON(http.StatusOK, res)
	})

	return r
}

func openReadDB(path string) (*sql.DB, error) {
	return db.Open(path)
}

func parseSearchParams(c *gin.Context) (search.SearchParams, error) {
	p := search.SearchParams{
		Query:       firstNonEmpty(c.Query("q"), c.Query("name")),
		Platform:    c.Query("platform"),
		Region:      c.Query("region"),
		Developer:   c.Query("developer"),
		Publisher:   c.Query("publisher"),
		Genre:       c.Query("genre"),
		ESRB:        firstNonEmpty(c.Query("esrb"), c.Query("rating")),
		ReleaseType: c.Query("release_type"),
	}

	if raw := strings.TrimSpace(c.Query("year")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return p, errors.New("invalid year")
		}
		p.Year = &v
	}
	if raw := strings.TrimSpace(c.Query("min_rating")); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return p, errors.New("invalid min_rating")
		}
		p.MinRating = &v
	}
	if raw := strings.TrimSpace(firstNonEmpty(c.Query("max_players"), c.Query("players"))); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return p, errors.New("invalid max_players")
		}
		p.MaxPlayers = &v
	}
	if raw := strings.TrimSpace(c.Query("min_players")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return p, errors.New("invalid min_players")
		}
		p.MinPlayers = &v
	}
	if raw := strings.TrimSpace(c.Query("cooperative")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return p, errors.New("invalid cooperative boolean")
		}
		p.Cooperative = &v
	}
	if raw := strings.TrimSpace(firstNonEmpty(c.Query("database_id"), c.Query("id"))); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			return p, errors.New("invalid database_id")
		}
		p.DatabaseID = &v
	}
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return p, errors.New("invalid limit")
		}
		p.Limit = v
	}
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return p, errors.New("invalid page")
		}
		p.Page = v
	}
	return p, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
