// Package blob is YIV's image-storage abstraction (decisions/0011): a small
// Store interface with a local-disk driver for dev and an S3-compatible driver
// for prod (AWS S3, Cloudflare R2, MinIO — a config choice, not a code change).
// It depends on nothing else in the module; the attachment service drives it.
package blob

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound is returned by Open/Delete when the key does not exist.
var ErrNotFound = errors.New("blob: not found")

// Store persists opaque objects under a backend-agnostic key (a relative path
// for local, an object key for s3).
type Store interface {
	// Put writes data under key, recording contentType where the backend keeps
	// it (s3). Overwrites an existing object at the same key.
	Put(ctx context.Context, key, contentType string, data []byte) error
	// Open streams the object's bytes. The caller sets the response content type
	// from the stored attachment row, so Open does not return it.
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// URL returns a directly fetchable URL for key (a presigned or public URL),
	// or "" when this backend has none and the object must be streamed via Open.
	URL(ctx context.Context, key string) (string, error)
	// Delete removes the object. A missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// Options selects and configures a Store. Backend is "local" or "s3".
type Options struct {
	Backend string

	// local
	LocalRoot string

	// s3 (any S3-compatible store)
	Endpoint        string // empty for AWS S3
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	PublicBase      string // serve from a public/CDN base instead of presigning
	ForcePathStyle  bool
}

// New builds the Store named by opts.Backend.
func New(ctx context.Context, opts Options) (Store, error) {
	switch opts.Backend {
	case "local", "":
		return NewLocal(opts.LocalRoot)
	case "s3":
		return NewS3(ctx, opts)
	default:
		return nil, errors.New("blob: unknown backend " + opts.Backend)
	}
}
