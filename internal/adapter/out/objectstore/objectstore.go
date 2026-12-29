package objectstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const (
	timeout        = 10 * time.Second
	publishTimeout = 45 * time.Second
	maxObjectBytes = 32 << 20
)

// 有的反向代理会拒绝编码过的这些字符，所以链接里不用它们。
var urlUnsafe = regexp.MustCompile(`[/\\?#%;+]`)

type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PathStyle       bool
	// PublicURL 为空时不能调用 Publish，结尾不带斜杠。
	PublicURL string
}

type Store struct {
	client    *s3.Client
	bucket    string
	publicURL string
}

// 只在请求要求时才算校验和，因为有的兼容 S3 的服务不认 SDK 默认加上的校验和。
func New(cfg Config) *Store {
	client := s3.New(s3.Options{
		Region:                     cfg.Region,
		BaseEndpoint:               aws.String(cfg.Endpoint),
		UsePathStyle:               cfg.PathStyle,
		Credentials:                credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &Store{client: client, bucket: cfg.Bucket, publicURL: cfg.PublicURL}
}

func (s *Store) Put(ctx context.Context, key, contentType string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if _, err := s.client.PutObject(ctx, s.object(key, contentType, data)); err != nil {
		return fmt.Errorf("写入对象 %s：%w", key, err)
	}
	return nil
}

// DownloadPrefix 开头的键对外公开，过期规则由 migrate 设置。
const DownloadPrefix = "downloads/"

// 浏览器一律下载、不直接打开，否则别人上传的网页会在这个域名下运行脚本。
func (s *Store) Publish(ctx context.Context, name string, data []byte) (string, error) {
	key := DownloadPrefix + rand.Text() + "/" + strings.TrimLeft(urlUnsafe.ReplaceAllString(name, "_"), ".")
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	object := s.object(key, "application/octet-stream", data)
	object.ContentDisposition = aws.String("attachment")
	if _, err := s.client.PutObject(ctx, object); err != nil {
		return "", fmt.Errorf("写入公开的文件：%w", err)
	}
	return s.publicURL + (&url.URL{Path: "/" + key}).EscapedPath(), nil
}

func (s *Store) object(key, contentType string, data []byte) *s3.PutObjectInput {
	return &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          bytes.NewReader(data),
		ContentLength: aws.Int64(int64(len(data))),
		ContentType:   aws.String(contentType),
	}
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var missing *types.NoSuchKey
		if errors.As(err, &missing) {
			return nil, fmt.Errorf("读取对象 %s：%w", key, port.ErrNotFound)
		}
		return nil, fmt.Errorf("读取对象 %s：%w", key, err)
	}
	defer func() { _ = out.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(out.Body, maxObjectBytes+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("读取对象 %s：%w", key, err)
	case len(data) > maxObjectBytes:
		return nil, fmt.Errorf("对象 %s 超过了 %d 字节", key, maxObjectBytes)
	}
	return data, nil
}

// bucket 可能和别的程序共用，所以要保留 bucket 上已有的别的规则，只换掉编号是 id 的那一条。
// 规则只用 Filter.Prefix 和 Expiration.Days，Garage 和各家云厂商都支持这两项。
func (s *Store) SetExpiryRule(ctx context.Context, id, prefix string, days int32) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rules []types.LifecycleRule
	out, err := s.client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: aws.String(s.bucket)})
	var apiErr smithy.APIError
	switch {
	case err == nil:
		rules = out.Rules
	case errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchLifecycleConfiguration":
	default:
		return fmt.Errorf("读取 bucket %s 的生命周期规则：%w", s.bucket, err)
	}
	rules = slices.DeleteFunc(rules, func(r types.LifecycleRule) bool { return aws.ToString(r.ID) == id })
	rules = append(rules, types.LifecycleRule{
		ID:         aws.String(id),
		Status:     types.ExpirationStatusEnabled,
		Filter:     &types.LifecycleRuleFilter{Prefix: aws.String(prefix)},
		Expiration: &types.LifecycleExpiration{Days: aws.Int32(days)},
	})
	_, err = s.client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
		Bucket:                 aws.String(s.bucket),
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: rules},
	})
	if err != nil {
		return fmt.Errorf("设置 bucket %s 的生命周期规则：%w", s.bucket, err)
	}
	return nil
}

var (
	_ port.ImageStore  = (*Store)(nil)
	_ port.PublicFiles = (*Store)(nil)
)
