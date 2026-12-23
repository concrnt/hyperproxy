package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/sync/singleflight"
)

const (
	CachePath     = "/tmp/hyperproxy"
	MaxCacheSize  = 1024 * 1024 * 1024 // 1GB
	MaxImageBytes = 64 * 1024 * 1024
)

var reCleanedURL = regexp.MustCompile(`^(https?):/+([^/])`)
var group singleflight.Group

func CleanDiskCache() int64 {

	err := os.MkdirAll(CachePath, 0755)
	if err != nil {
		err := errors.Wrap(err, "Failed to create cache directory")
		fmt.Println(err)
	}

	entries, err := os.ReadDir(CachePath)
	if err != nil {
		fmt.Println(err)
		return -1
	}

	files := make([]os.FileInfo, 0)

	totalSize := int64(0)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			fmt.Println(err)
			continue
		}

		if info.IsDir() {
			continue
		}

		files = append(files, info)
		totalSize += info.Size()
	}

	if totalSize < MaxCacheSize {
		return totalSize
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].ModTime().Before(files[j].ModTime())
	})

	threadhold := 0.8 * MaxCacheSize

	for _, file := range files {
		if totalSize < int64(threadhold) {
			break
		}
		filePath := filepath.Join(CachePath, file.Name())
		err := os.Remove(filePath)
		if err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println("Evicted: ", filePath)
		totalSize -= file.Size()
	}

	return totalSize
}

func ImageHandler(c echo.Context) error {
	ctx, span := tracer.Start(c.Request().Context(), "ImageHandler")
	defer span.End()

	// setup cors
	c.Response().Header().Set("Access-Control-Allow-Origin", "*")
	c.Response().Header().Set("Access-Control-Allow-Methods", "GET")

	subpath := strings.TrimPrefix(c.Request().RequestURI, "/image/")

	splitter := strings.Index(subpath, "/")
	if splitter == -1 {
		err := errors.New("Failed to split the path")
		span.RecordError(err)
		return c.String(400, err.Error())
	}
	operator := subpath[:splitter]
	span.SetAttributes(attribute.String("operator", operator))

	split := strings.Split(operator, ",")
	mainOp := split[0]
	subOp := ""
	if len(split) > 1 {
		subOp = split[1]
	}

	split = strings.Split(mainOp, "x")
	if len(split) != 2 {
		err := errors.New("Failed to split the operator")
		span.RecordError(err)
		return c.String(400, err.Error())
	}

	widthStr := split[0]
	heightStr := split[1]

	width := 0
	if widthStr != "" {
		var err error
		width, err = strconv.Atoi(widthStr)
		if err != nil {
			err := errors.Wrap(err, "Failed to parse width")
			span.RecordError(err)
			return c.String(400, err.Error())
		}
	}

	height := 0
	if heightStr != "" {
		var err error
		height, err = strconv.Atoi(heightStr)
		if err != nil {
			err := errors.Wrap(err, "Failed to parse height")
			span.RecordError(err)
			return c.String(400, err.Error())
		}
	}

	remoteURL := subpath[splitter+1:]
	remoteURL = reCleanedURL.ReplaceAllString(remoteURL, "$1://$2")
	span.SetAttributes(attribute.String("remoteURL", remoteURL))

	fmt.Println("Request:", remoteURL, width, height)

	originalCacheKeyBytes := sha256.Sum256([]byte(remoteURL))
	originalCacheKey := hex.EncodeToString(originalCacheKeyBytes[:])
	originalCachePath := filepath.Join(CachePath, originalCacheKey)

	requestCacheKeyBytes := sha256.Sum256([]byte(c.Request().RequestURI))
	requestCacheKey := hex.EncodeToString(requestCacheKeyBytes[:])
	requestCachePath := filepath.Join(CachePath, requestCacheKey)

	// check cache
	if _, err := os.Stat(requestCachePath + ".data"); err == nil {
		fmt.Println("  Cache hit")
		c.Response().Header().Set("Content-Type", "image/webp")
		c.Response().Header().Set("Cache-Control", "public, max-age=86400, s-maxage=86400, immutable")
		return c.File(requestCachePath + ".data")
	}

	// check if the original image is already cached
	data_cached := false
	header_cached := false

	if _, err := os.Stat(originalCachePath + ".data"); err == nil {
		data_cached = true
	}

	header, err := os.Open(originalCachePath + ".header")
	if err == nil {
		header_cached = true
	}

	resp := &http.Response{}

	if !data_cached || !header_cached {
		fmt.Println("  Fetch Original Image")

		_, err, shared := group.Do(originalCacheKey, func() (interface{}, error) {

			parsedUrl, err := url.Parse(remoteURL)
			if err != nil {
				err := errors.Wrap(err, "Failed to parse URL")
				span.RecordError(err)
				return nil, echo.NewHTTPError(400, err.Error())
			}

			if parsedUrl.Scheme != "http" && parsedUrl.Scheme != "https" {
				err := errors.New("Invalid URL scheme")
				span.RecordError(err)
				return nil, echo.NewHTTPError(400, err.Error())
			}

			_, fetchSpan := tracer.Start(ctx, "FetchImage")

			req, err := http.NewRequest("GET", remoteURL, nil)
			if err != nil {
				err := errors.Wrap(err, "Failed to create request")
				fetchSpan.RecordError(err)
				return nil, echo.NewHTTPError(500, err.Error())
			}
			ua := config.UserAgents[parsedUrl.Hostname()]
			if ua == "" {
				ua = useragent
			}
			req.Header.Set("User-Agent", ua)
			resp, err = client.Do(req)
			if err != nil {
				if errors.Is(err, errDeniedAddress) {
					fetchSpan.RecordError(err)
					return nil, echo.NewHTTPError(403, errDeniedAddress.Error())
				}
				err := errors.Wrap(err, "Failed to fetch image")
				fetchSpan.RecordError(err)
				return nil, echo.NewHTTPError(404, err.Error())
			}
			defer resp.Body.Close()

			contentType := resp.Header.Get("Content-Type")

			if resp.StatusCode != 200 {
				err := errors.New("fetch image response code is not 200")
				fetchSpan.SetAttributes(attribute.Int("statusCode", resp.StatusCode))
				fetchSpan.RecordError(err)
				// 取得先の 5xx をそのまま返すと hyperproxy 自身の障害と区別できない
				if resp.StatusCode >= 500 {
					return nil, echo.NewHTTPError(404, err.Error())
				}
				return nil, echo.NewHTTPError(resp.StatusCode, err.Error())
			}

			// check if the image is valid
			if !strings.HasPrefix(contentType, "image/") {
				err := errors.New("Invalid image")
				fetchSpan.RecordError(err)
				return nil, echo.NewHTTPError(400, err.Error())
			}

			if resp.ContentLength > MaxImageBytes {
				err := errors.New("Image too large")
				fetchSpan.RecordError(err)
				return nil, echo.NewHTTPError(413, err.Error())
			}

			fetchSpan.End()

			// save the image to cache
			err = os.MkdirAll(CachePath, 0755)
			if err != nil {
				err := errors.Wrap(err, "Failed to create cache directory")
				span.RecordError(err)
				return nil, echo.NewHTTPError(500, err.Error())
			}

			cache, err := os.Create(originalCachePath + ".datawip")
			if err != nil {
				err := errors.Wrap(err, "Failed to create cache file")
				span.RecordError(err)
				return nil, echo.NewHTTPError(500, err.Error())
			}
			n, err := io.Copy(cache, io.LimitReader(resp.Body, MaxImageBytes+1))
			cache.Close()
			if err != nil || n > MaxImageBytes {
				os.Remove(originalCachePath + ".datawip")
				if err != nil {
					err := errors.Wrap(err, "Failed to download image")
					span.RecordError(err)
					return nil, echo.NewHTTPError(404, err.Error())
				}
				err := errors.New("Image too large")
				span.RecordError(err)
				return nil, echo.NewHTTPError(413, err.Error())
			}

			cache, err = os.Create(originalCachePath + ".headwip")
			if err != nil {
				err := errors.Wrap(err, "Failed to create cache file")
				span.RecordError(err)
				return nil, echo.NewHTTPError(500, err.Error())
			}
			defer cache.Close()
			resp.Write(cache)

			err = os.Rename(originalCachePath+".datawip", originalCachePath+".data")
			if err != nil {
				err := errors.Wrap(err, "Failed to rename cache file")
				span.RecordError(err)
			}

			err = os.Rename(originalCachePath+".headwip", originalCachePath+".header")
			if err != nil {
				err := errors.Wrap(err, "Failed to rename cache file")
				span.RecordError(err)
			}

			return nil, nil
		})

		if err != nil {
			return err
		}

		if shared {
			fmt.Println("  (requests shared)")
		}

	} else {
		fmt.Println("  Original Image Cache found")
		var err error
		resp, err = http.ReadResponse(bufio.NewReader(header), nil)
		if err != nil {
			err := errors.Wrap(err, "Failed to read response")
			span.RecordError(err)
			return c.String(500, err.Error())
		}
	}

	if subOp != "webp" && resp.Header.Get("Content-Type") == "image/svg+xml" {
		fmt.Println("  Returning original image")
		c.Response().Header().Set("Cache-Control", "public, max-age=86400, s-maxage=86400, immutable")
		c.Response().Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		return c.File(originalCachePath + ".data")
	}

	apng := strings.HasSuffix(remoteURL, ".apng")
	// 同じ .datawip へ並行に書くと、先に rename された .data を後続が書き換え中のまま配信してしまう
	ok, _, _ := group.Do(requestCacheKey, func() (interface{}, error) {
		ok := resizeImage(originalCachePath+".data", requestCachePath+".datawip", width, height, apng)
		if ok == 0 {
			err := os.Rename(requestCachePath+".datawip", requestCachePath+".data")
			if err != nil {
				err := errors.Wrap(err, "Failed to rename cache file")
				span.RecordError(err)
			}
		}
		return ok, nil
	})
	if ok != 0 {
		fmt.Println("  [error] Resize Fail Returning original image")
		err := errors.New("Failed to resize image")
		span.RecordError(err)
		c.Response().Header().Set("Cache-Control", "public, max-age=86400, s-maxage=86400, immutable")
		c.Response().Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		return c.File(originalCachePath + ".data")
	}

	fmt.Println("  Returning resized image")
	c.Response().Header().Set("Content-Type", "image/webp")
	c.Response().Header().Set("Cache-Control", "public, max-age=86400, s-maxage=86400, immutable")
	return c.File(requestCachePath + ".data")
}
