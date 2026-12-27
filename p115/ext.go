package p115

import (
	"context"
	"fmt"
	"strings"

	"github.com/deadblue/elevengo"
	"github.com/zhifengle/rss2cloud/cloudfs"
)

func parseLabelColor(raw string) (elevengo.LabelColor, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "blank":
		return elevengo.LabelColorBlank, nil
	case "red":
		return elevengo.LabelColorRed, nil
	case "orange":
		return elevengo.LabelColorOrange, nil
	case "yellow":
		return elevengo.LabelColorYellow, nil
	case "green":
		return elevengo.LabelColorGreen, nil
	case "blue":
		return elevengo.LabelColorBlue, nil
	case "purple":
		return elevengo.LabelColorPurple, nil
	case "gray", "grey":
		return elevengo.LabelColorGray, nil
	default:
		return elevengo.LabelColorBlank, fmt.Errorf("%w: invalid label color %q", cloudfs.ErrInvalidName, raw)
	}
}

func formatLabelColor(c elevengo.LabelColor) string {
	switch c {
	case elevengo.LabelColorRed:
		return "red"
	case elevengo.LabelColorOrange:
		return "orange"
	case elevengo.LabelColorYellow:
		return "yellow"
	case elevengo.LabelColorGreen:
		return "green"
	case elevengo.LabelColorBlue:
		return "blue"
	case elevengo.LabelColorPurple:
		return "purple"
	case elevengo.LabelColorGray:
		return "gray"
	default:
		return "blank"
	}
}

// SetStar implements cloudfs.Starrer.
func (fs *FileSystem) SetStar(ctx context.Context, entryID string, star bool) error {
	return fs.runThrottledMutation(ctx, "fs.star", func() error {
		return fs.agent.FileSetStar(entryID, star)
	})
}

// ListStarred implements cloudfs.Starrer.
func (fs *FileSystem) ListStarred(ctx context.Context) ([]cloudfs.Entry, error) {
	var items []cloudfs.Entry
	err := fs.runThrottled(ctx, "fs.star", func() error {
		it, callErr := fs.agent.FileWithStar()
		if callErr != nil {
			return callErr
		}
		items = make([]cloudfs.Entry, 0, it.Count())
		for _, f := range it.Items() {
			items = append(items, entryFromFile(f))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// ListLabels implements cloudfs.Labeler.
func (fs *FileSystem) ListLabels(ctx context.Context) ([]cloudfs.Label, error) {
	var labels []cloudfs.Label
	err := fs.runThrottled(ctx, "fs.label", func() error {
		it, callErr := fs.agent.LabelIterate()
		if callErr != nil {
			return callErr
		}
		labels = make([]cloudfs.Label, 0, it.Count())
		for _, l := range it.Items() {
			labels = append(labels, cloudfs.Label{
				ID:    l.Id,
				Name:  l.Name,
				Color: formatLabelColor(l.Color),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return labels, nil
}

// CreateLabel implements cloudfs.Labeler.
func (fs *FileSystem) CreateLabel(ctx context.Context, name, color string) (cloudfs.Label, error) {
	c, err := parseLabelColor(color)
	if err != nil {
		return cloudfs.Label{}, err
	}
	var id string
	if err := fs.runThrottledMutation(ctx, "fs.label", func() error {
		var callErr error
		id, callErr = fs.agent.LabelCreate(name, c)
		return callErr
	}); err != nil {
		return cloudfs.Label{}, err
	}
	return cloudfs.Label{
		ID:    id,
		Name:  name,
		Color: formatLabelColor(c),
	}, nil
}

// DeleteLabel implements cloudfs.Labeler.
func (fs *FileSystem) DeleteLabel(ctx context.Context, labelID string) error {
	return fs.runThrottledMutation(ctx, "fs.label", func() error {
		return fs.agent.LabelDelete(labelID)
	})
}

// SetLabels implements cloudfs.Labeler.
func (fs *FileSystem) SetLabels(ctx context.Context, entryID string, labelIDs []string) error {
	return fs.runThrottledMutation(ctx, "fs.label", func() error {
		return fs.agent.FileSetLabels(entryID, labelIDs...)
	})
}

// ListByLabel implements cloudfs.Labeler.
func (fs *FileSystem) ListByLabel(ctx context.Context, labelID string) ([]cloudfs.Entry, error) {
	var items []cloudfs.Entry
	err := fs.runThrottled(ctx, "fs.label", func() error {
		it, callErr := fs.agent.FileWithLabel(labelID)
		if callErr != nil {
			return callErr
		}
		items = make([]cloudfs.Entry, 0, it.Count())
		for _, f := range it.Items() {
			items = append(items, entryFromFile(f))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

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
