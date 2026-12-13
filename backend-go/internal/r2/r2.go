package r2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

var allowedPosterExtensions = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
}

var errNotConfigured = errors.New("r2 client not configured")

type ObjectInfo struct {
	Key          string
	Size         int64
	LastModified time.Time
	ETag         string
}

type Client struct {
	bucket    string
	s3        *s3.Client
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
		s3:        s3Client,
		presigner: s3.NewPresignClient(s3Client),
	}
}

func (c *Client) IsConfigured() bool {
	return c != nil && c.s3 != nil && c.presigner != nil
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

	folder := safeTitle
	if year > 0 {
		folder = fmt.Sprintf("%s (%d)", safeTitle, year)
	}
	if strings.EqualFold(mediaType, "adult") {
		return fmt.Sprintf("adult/%s/%s%s.%s", folder, folder, subSuffix, ext), mime, nil
	}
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

func BuildPosterKey(title string, year int, filename string) (key string, contentType string, err error) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	if ext == "" {
		ext = "jpg"
	}
	mime, ok := allowedPosterExtensions[ext]
	if !ok {
		return "", "", fmt.Errorf("unsupported poster extension: .%s", ext)
	}
	safeTitle := SanitizeSegment(title)
	if safeTitle == "" {
		safeTitle = "media"
	}
	stamp := time.Now().UTC().Unix()
	if year > 0 {
		return fmt.Sprintf("posters/%s (%d)-%d.%s", safeTitle, year, stamp, ext), mime, nil
	}
	return fmt.Sprintf("posters/%s-%d.%s", safeTitle, stamp, ext), mime, nil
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

func (c *Client) ListObjects(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	if !c.IsConfigured() {
		return nil, errNotConfigured
	}
	input := &s3.ListObjectsV2Input{
		Bucket: aws.String(c.bucket),
	}
	if prefix != "" {
		input.Prefix = aws.String(prefix)
	}
	paginator := s3.NewListObjectsV2Paginator(c.s3, input)
	var objects []ObjectInfo
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			info := ObjectInfo{
				Key:  aws.ToString(obj.Key),
				Size: aws.ToInt64(obj.Size),
				ETag: strings.Trim(aws.ToString(obj.ETag), `"`),
			}
			if obj.LastModified != nil {
				info.LastModified = *obj.LastModified
			}
			objects = append(objects, info)
		}
	}
	return objects, nil
}

func (c *Client) PutObject(ctx context.Context, key, contentType string, body io.Reader) error {
	if !c.IsConfigured() {
		return errNotConfigured
	}
	if f, ok := body.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Size() > multipartThreshold {
			return c.putFileMultipart(ctx, key, contentType, f, fi.Size())
		}
	}
	_, err := c.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
		Body:        body,
	})
	return err
}
