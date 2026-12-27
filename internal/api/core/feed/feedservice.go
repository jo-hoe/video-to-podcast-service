// Package feed builds podcast feeds from stored podcast items.
package feed

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"

	"github.com/jo-hoe/video-to-podcast-service/internal/api/core"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/common"
	"github.com/jo-hoe/video-to-podcast-service/internal/api/core/database"

	"github.com/jo-hoe/gofeedx"
)

const (
	defaultURLSuffix   = "rss.xml"
	defaultDescription = "Podcast Feed of"
	mp3KeyAttribute    = "artist"
)

// FeedService builds podcast feeds from the core service's podcast items.
type FeedService struct { //nolint:revive // stutter: FeedService is the established public name used across packages
	coreservice  core.Service
	feedBasePort string
	feedItemPath string
}

// NewFeedService creates a new FeedService.
func NewFeedService(
	coreService core.Service,
	feedBasePort string,
	feedItemPath string) *FeedService {
	return &FeedService{
		coreservice:  coreService,
		feedBasePort: feedBasePort,
		feedItemPath: feedItemPath,
	}
}

// GetFeeds builds the collection of feeds for all podcast items, using baseURL
// for generated links.
func (fp *FeedService) GetFeeds(baseURL *url.URL) (feedCollector []*gofeedx.Feed, err error) {
	feedCollector = make([]*gofeedx.Feed, 0)

	podcastItems, err := fp.coreservice.GetDatabaseService().GetAllPodcastItems()
	if err != nil {
		return nil, fmt.Errorf("could not get podcast items: %w", err)
	}

	for _, podcastItem := range podcastItems {
		// create feed item from podcast item
		item, err := fp.createFeedItem(baseURL, podcastItem)
		if err != nil {
			return nil, fmt.Errorf("could not create feed item: %w", err)
		}

		directoryName := filepath.Base(filepath.Dir(podcastItem.AudioFilePath))
		feed := fp.getFeedWithAuthor(directoryName, feedCollector)
		if feed == nil {
			feed = fp.createFeed(baseURL, directoryName, podcastItem.AudioFilePath)
			if feed == nil {
				return nil, fmt.Errorf("could not create feed for %q", directoryName)
			}
			feedCollector = append(feedCollector, feed)
		}
		feed.Items = append(feed.Items, item)

		// inject image if not already set, using the thumbnail of the podcast item
		if feed.Image == nil {
			feed.Image = &gofeedx.Image{
				Url:   podcastItem.Thumbnail,
				Link:  podcastItem.Thumbnail,
				Title: directoryName,
			}
		}
	}

	return feedCollector, nil
}

func (fp *FeedService) getFeedWithAuthor(author string, feeds []*gofeedx.Feed) *gofeedx.Feed {
	for _, feed := range feeds {
		if feed.Author != nil && feed.Author.Name == author {
			return feed
		}
	}
	return nil
}

func (fp *FeedService) createFeedItem(baseURL *url.URL, podcastItem *database.PodcastItem) (*gofeedx.Item, error) {
	fileinfo, err := os.Stat(podcastItem.AudioFilePath)
	if err != nil {
		return nil, fmt.Errorf("could not get file info for %s: %w", podcastItem.AudioFilePath, err)
	}
	if fileinfo.IsDir() {
		return nil, fmt.Errorf("expected file but got directory: %s", podcastItem.AudioFilePath)
	}

	link := fp.coreservice.GetLinkToAudioFile(baseURL, fp.feedItemPath, podcastItem.AudioFilePath)

	itemBuilder := gofeedx.NewItem(podcastItem.Title).
		WithGUID(podcastItem.ID, "false").
		WithLink(link).
		WithDescription(podcastItem.Description).
		WithAuthor(common.ValueOrDefault(podcastItem.Author, ""), "").
		WithCreated(podcastItem.CreatedAt).
		WithUpdated(podcastItem.UpdatedAt).
		WithEnclosure(link, fileinfo.Size(), "audio/mpeg").
		WithDurationSeconds(int(podcastItem.DurationInMilliseconds / 1000)).
		WithPSPImageHref(podcastItem.Thumbnail)

	item, err := itemBuilder.Build()
	if err != nil {
		return nil, fmt.Errorf("building feed item: %w", err)
	}
	return item, nil
}

func (fp *FeedService) createFeed(baseURL *url.URL, author string, filepath string) *gofeedx.Feed {
	selfURL := fp.coreservice.GetLinkToFeed(baseURL, fp.feedItemPath, filepath)

	feedBuilder := gofeedx.NewFeed(author).
		WithLink(selfURL).
		WithDescription(fmt.Sprintf("%s %s", defaultDescription, author)).
		WithAuthor(author, "").
		WithFeedURL(selfURL)

	built, err := feedBuilder.Build()
	if err != nil {
		slog.Error("failed to build feed", "error", err)
		return nil
	}
	return built
}
