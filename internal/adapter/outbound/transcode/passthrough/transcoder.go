package passthrough

import (
	"context"

	"commissary/internal/application/port"
)

type Transcoder struct{}

func New() *Transcoder { return &Transcoder{} }

var _ port.Transcoder = (*Transcoder)(nil)

func (t *Transcoder) Available() bool { return false }

func (t *Transcoder) Transcode(ctx context.Context, req port.TranscodeRequest) (port.TranscodeResult, error) {
	return port.TranscodeResult{}, nil
}
