// Package artifact defines shared classifications for artifact handling errors.
package artifact

import "errors"

var (
	// ErrDownload identifies failures fetching artifact bytes from the API.
	ErrDownload = errors.New("artifact download failed")
	// ErrIncompatible identifies untrusted, corrupt, unsafe, or oversized content.
	ErrIncompatible = errors.New("artifact incompatible")
	// ErrFilesystem identifies local filesystem failures while handling artifacts.
	ErrFilesystem = errors.New("artifact filesystem failure")
)
