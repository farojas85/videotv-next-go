package r2

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	multipartThreshold = 1 << 30  // files above 1 GiB use multipart (single PUT max is 5 GiB)
	multipartPartSize  = 64 << 20 // 64 MiB parts
)

// putFileMultipart uploads a large local file in parts (needed for transcoded movies > 5 GiB).
func (c *Client) putFileMultipart(ctx context.Context, key, contentType string, f *os.File, size int64) error {
	created, err := c.s3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return fmt.Errorf("create multipart: %w", err)
	}
	abort := func() {
		_, _ = c.s3.AbortMultipartUpload(context.Background(), &s3.AbortMultipartUploadInput{
			Bucket: aws.String(c.bucket), Key: aws.String(key), UploadId: created.UploadId,
		})
	}

	var parts []types.CompletedPart
	buf := make([]byte, multipartPartSize)
	for partNum := int32(1); ; partNum++ {
		n, rerr := io.ReadFull(f, buf)
		if n > 0 {
			out, err := c.s3.UploadPart(ctx, &s3.UploadPartInput{
				Bucket:        aws.String(c.bucket),
				Key:           aws.String(key),
				UploadId:      created.UploadId,
				PartNumber:    aws.Int32(partNum),
				Body:          bytes.NewReader(buf[:n]),
				ContentLength: aws.Int64(int64(n)),
			})
			if err != nil {
				abort()
				return fmt.Errorf("upload part %d: %w", partNum, err)
			}
			parts = append(parts, types.CompletedPart{ETag: out.ETag, PartNumber: aws.Int32(partNum)})
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			abort()
			return rerr
		}
	}
	_, err = c.s3.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          aws.String(c.bucket),
		Key:             aws.String(key),
		UploadId:        created.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		abort()
		return fmt.Errorf("complete multipart: %w", err)
	}
	_ = size
	return nil
}
