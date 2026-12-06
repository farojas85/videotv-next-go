package r2

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var unsafeChars = regexp.MustCompile(`[\\/:*?"<>|]`)

var allowedExtensions = map[string]string{
	"mp4":  "video/mp4",
	"mkv":  "video/x-matroska",
	"webm": "video/webm",
	"mov":  "video/quicktime",
	"avi":  "video/x-msvideo",
	"srt":  "application/x-subrip",
	"vtt":  "text/vtt",
}

type Client struct {
	bucket    string
	presigner *s3.PresignClient
}

func NewClient(accessKey, secretKey, bucket, endpoint string) *Client {
	if accessKey == "" || secretKey == "" || endpoint == "" {
		return &Client{bucket: bucket}
	}
	cfg := aws.Config{
		Region:      "auto",
		Credentials: credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
	}
	s3Client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	return &Client{
		bucket:    bucket,
		presigner: s3.NewPresignClient(s3Client),
	}
}

func SanitizeSegment(s string) string {
	cleaned := unsafeChars.ReplaceAllString(strings.TrimSpace(s), "")
	cleaned = strings.ReplaceAll(cleaned, "..", "")
	return strings.TrimSpace(cleaned)
}

func BuildMediaKey(mediaType, title string, year int, season, episode int, episodeTitle, filename, subtitleLang string) (key string, contentType string, err error) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	if ext == "" {
		ext = "mp4"
	}
	mime, ok := allowedExtensions[ext]
	if !ok {
		return "", "", fmt.Errorf("unsupported file extension: .%s", ext)
	}

	safeTitle := SanitizeSegment(title)
	if safeTitle == "" {
		return "", "", fmt.Errorf("invalid title")
	}

	isSub := ext == "srt" || ext == "vtt"
	subSuffix := ""
	if isSub && subtitleLang != "" {
		subSuffix = "." + strings.ToLower(subtitleLang)
	}

	folder := fmt.Sprintf("%s (%d)", safeTitle, year)
	if strings.EqualFold(mediaType, "movie") {
		return fmt.Sprintf("movies/%s/%s%s.%s", folder, folder, subSuffix, ext), mime, nil
	}

	safeEp := SanitizeSegment(episodeTitle)
	epPart := ""
	if safeEp != "" {
		epPart = " - " + safeEp
	}
	return fmt.Sprintf("shows/%s/Season %02d/%s - S%02dE%02d%s%s.%s",
		folder, season, safeTitle, season, episode, epPart, subSuffix, ext), mime, nil
}

// KeyFromMediaPath converts a Jellyfin container path (/media/movies/...) to an R2 object key (movies/...).
func KeyFromMediaPath(path string) string {
	p := strings.TrimPrefix(strings.TrimSpace(path), "/media/")
	return strings.TrimPrefix(p, "/")
}

func (c *Client) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if c.presigner == nil {
		return fmt.Sprintf("https://r2-placeholder.local/%s?ttl=%ds", key, int(ttl.Seconds())), nil
	}
	res, err := c.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

func (c *Client) PresignPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error) {
	if c.presigner == nil {
		return fmt.Sprintf("https://r2-upload-placeholder.local/%s?ttl=%ds", key, int(ttl.Seconds())), nil
	}
	res, err := c.presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}
