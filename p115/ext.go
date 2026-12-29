package p115

import (
	"context"
	"fmt"

	"github.com/deadblue/elevengo"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

// GetLink implements cloudfs.LinkProvider.
func (fs *FileSystem) GetLink(ctx context.Context, entry cloudfs.Entry, kind cloudfs.LinkKind) (cloudfs.LinkResult, error) {
	if entry.PickCode == "" {
		return cloudfs.LinkResult{}, fmt.Errorf("%w: entry has no pick_code", cloudfs.ErrProviderFailure)
	}
	switch kind {
	case "", cloudfs.LinkKindDownload:
		var ticket elevengo.DownloadTicket
		if err := fs.runThrottled(ctx, "fs.link", func() error {
			return fs.agent.DownloadCreateTicket(entry.PickCode, &ticket)
		}); err != nil {
			return cloudfs.LinkResult{}, err
		}
		return cloudfs.LinkResult{
			Kind:           cloudfs.LinkKindDownload,
			URL:            ticket.Url,
			Headers:        ticket.Headers,
			RequiresCookie: true,
			FileName:       ticket.FileName,
			FileSize:       ticket.FileSize,
		}, nil
	case cloudfs.LinkKindVideo:
		var ticket elevengo.VideoTicket
		if err := fs.runThrottled(ctx, "fs.link", func() error {
			return fs.agent.VideoCreateTicket(entry.PickCode, &ticket)
		}); err != nil {
			return cloudfs.LinkResult{}, err
		}
		return cloudfs.LinkResult{
			Kind:           cloudfs.LinkKindVideo,
			URL:            ticket.Url,
			Headers:        ticket.Headers,
			RequiresCookie: true,
			FileName:       ticket.FileName,
			FileSize:       ticket.FileSize,
			Duration:       ticket.Duration,
			Width:          ticket.Width,
			Height:         ticket.Height,
		}, nil
	case cloudfs.LinkKindImage:
		var imgURL string
		if err := fs.runThrottled(ctx, "fs.link", func() error {
			var callErr error
			imgURL, callErr = fs.agent.ImageGetUrl(entry.PickCode)
			return callErr
		}); err != nil {
			return cloudfs.LinkResult{}, err
		}
		return cloudfs.LinkResult{
			Kind:           cloudfs.LinkKindImage,
			URL:            imgURL,
			RequiresCookie: false,
			FileName:       entry.Name,
			FileSize:       entry.Size,
		}, nil
	default:
		return cloudfs.LinkResult{}, fmt.Errorf("%w: unsupported link kind %q", cloudfs.ErrInvalidName, kind)
	}
}
