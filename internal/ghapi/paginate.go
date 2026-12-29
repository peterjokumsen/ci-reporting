// Package ghapi provides bounded GitHub CLI API enumeration helpers.
package ghapi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

const (
	// DefaultMaxPages bounds pagination for bounded API enumeration.
	DefaultMaxPages = 10
	// PageSize requests the maximum supported GitHub API page size.
	PageSize = 100
)

// ErrIncomplete indicates an enumeration could not be proven complete.
var ErrIncomplete = errors.New("GitHub API enumeration incomplete")

// Runner executes gh with the provided arguments and returns stdout.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Paginate fetches bounded API pages and requires complete enumeration before
// returning results. total_count is required to be satisfied when reported.
func Paginate[T any](
	ctx context.Context,
	runner func(context.Context, ...string) ([]byte, error),
	description string,
	endpoint string,
	query url.Values,
	maxPages int,
	decode func([]byte) ([]T, int, error),
) ([]T, error) {
	if maxPages <= 0 {
		maxPages = DefaultMaxPages
	}
	var all []T
	for page := 1; page <= maxPages; page++ {
		raw, err := runner(ctx, "api", pageURL(endpoint, query, page))
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", description, err)
		}
		items, total, err := decode(raw)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", description, err)
		}
		if total < 0 {
			return nil, fmt.Errorf("%w: %s reported invalid total_count %d", ErrIncomplete, description, total)
		}
		all = append(all, items...)
		complete, err := pageComplete(description, len(items), len(all), total)
		if err != nil {
			return nil, err
		}
		if complete {
			if all == nil {
				return make([]T, 0), nil
			}
			return all, nil
		}
	}
	return nil, fmt.Errorf("%w: %s exceeded %d pages", ErrIncomplete, description, maxPages)
}

func pageURL(endpoint string, query url.Values, page int) string {
	values := url.Values{}
	for key, entries := range query {
		for _, value := range entries {
			values.Add(key, value)
		}
	}
	values.Set("per_page", strconv.Itoa(PageSize))
	values.Set("page", strconv.Itoa(page))
	return endpoint + "?" + values.Encode()
}

func pageComplete(description string, pageItems, accumulated, total int) (bool, error) {
	if total <= 0 {
		return pageItems < PageSize, nil
	}
	if accumulated >= total {
		return true, nil
	}
	if pageItems == 0 {
		return false, fmt.Errorf("%w: %s returned %d of %d entries", ErrIncomplete, description, accumulated, total)
	}
	return false, nil
}

// EnsureUniqueIDs rejects duplicate identifiers in an enumerated collection.
func EnsureUniqueIDs[T any](items []T, id func(T) int64, description string) error {
	seen := make(map[int64]bool, len(items))
	for _, item := range items {
		value := id(item)
		if seen[value] {
			return fmt.Errorf("%w: duplicate %s id %d", ErrIncomplete, description, value)
		}
		seen[value] = true
	}
	return nil
}
