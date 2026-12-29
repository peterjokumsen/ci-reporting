package ghapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

type paginationPage struct {
	TotalCount int `json:"total_count"`
	Items      []struct {
		ID int `json:"id"`
	} `json:"items"`
}

func decodeTestPage(raw []byte) ([]int, int, error) {
	var page paginationPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, 0, err
	}
	items := make([]int, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, item.ID)
	}
	return items, page.TotalCount, nil
}

func encodeTestPage(ids []int, total int) []byte {
	page := paginationPage{TotalCount: total}
	for _, id := range ids {
		page.Items = append(page.Items, struct {
			ID int `json:"id"`
		}{ID: id})
	}
	raw, _ := json.Marshal(page)
	return raw
}

func TestPaginateFollowsPagesAndPreservesQuery(t *testing.T) {
	var calls []string
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		parsed, err := url.Parse("https://example.test/" + args[1])
		if err != nil {
			t.Fatal(err)
		}
		if parsed.Query().Get("name") != "shots" || parsed.Query().Get("per_page") != "100" {
			t.Fatalf("query = %s", parsed.RawQuery)
		}
		if parsed.Query().Get("page") == "1" {
			ids := make([]int, 100)
			for index := range ids {
				ids[index] = index + 1
			}
			return encodeTestPage(ids, 101), nil
		}
		return encodeTestPage([]int{101}, 101), nil
	}
	items, err := Paginate(context.Background(), runner, "test items", "repos/o/r/items", url.Values{"name": {"shots"}}, 3, decodeTestPage)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 101 || items[100] != 101 {
		t.Fatalf("items = %d last=%d", len(items), items[len(items)-1])
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestPaginateHandlesMissingTotalAndEmptyResults(t *testing.T) {
	page := 0
	runner := func(context.Context, ...string) ([]byte, error) {
		page++
		if page == 1 {
			ids := make([]int, 100)
			return encodeTestPage(ids, 0), nil
		}
		return encodeTestPage([]int{100}, 0), nil
	}
	items, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 0, decodeTestPage)
	if err != nil || len(items) != 101 {
		t.Fatalf("items=%d err=%v", len(items), err)
	}

	emptyRunner := func(context.Context, ...string) ([]byte, error) {
		return encodeTestPage(nil, 0), nil
	}
	empty, err := Paginate(context.Background(), emptyRunner, "items", "endpoint", nil, 1, decodeTestPage)
	if err != nil || len(empty) != 0 || empty == nil {
		t.Fatalf("empty=%v err=%v", empty, err)
	}
}

func TestPaginateRejectsIncompleteAndInvalidResponses(t *testing.T) {
	t.Run("short before total", func(t *testing.T) {
		page := 0
		runner := func(context.Context, ...string) ([]byte, error) {
			page++
			if page == 1 {
				ids := make([]int, 100)
				return encodeTestPage(ids, 150), nil
			}
			return encodeTestPage(nil, 150), nil
		}
		_, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 3, decodeTestPage)
		if !errors.Is(err, ErrIncomplete) {
			t.Fatalf("expected incomplete error, got %v", err)
		}
	})
	t.Run("page limit", func(t *testing.T) {
		runner := func(context.Context, ...string) ([]byte, error) {
			ids := make([]int, 100)
			return encodeTestPage(ids, 1000), nil
		}
		_, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 2, decodeTestPage)
		if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "exceeded 2 pages") {
			t.Fatalf("expected page limit error, got %v", err)
		}
	})
	t.Run("negative total", func(t *testing.T) {
		runner := func(context.Context, ...string) ([]byte, error) {
			return encodeTestPage(nil, -1), nil
		}
		_, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 2, decodeTestPage)
		if !errors.Is(err, ErrIncomplete) {
			t.Fatalf("expected invalid total error, got %v", err)
		}
	})
	t.Run("runner error", func(t *testing.T) {
		runner := func(context.Context, ...string) ([]byte, error) {
			return nil, errors.New("network")
		}
		_, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 2, decodeTestPage)
		if err == nil || !strings.Contains(err.Error(), "network") {
			t.Fatalf("expected runner error, got %v", err)
		}
	})
	t.Run("decode error", func(t *testing.T) {
		runner := func(context.Context, ...string) ([]byte, error) {
			return []byte("not-json"), nil
		}
		_, err := Paginate(context.Background(), runner, "items", "endpoint", nil, 2, decodeTestPage)
		if err == nil || !strings.Contains(err.Error(), "parse items") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})
}

func TestEnsureUniqueIDs(t *testing.T) {
	type item struct{ id int64 }
	if err := EnsureUniqueIDs([]item{{1}, {2}}, func(value item) int64 { return value.id }, "artifact"); err != nil {
		t.Fatal(err)
	}
	err := EnsureUniqueIDs([]item{{1}, {1}}, func(value item) int64 { return value.id }, "artifact")
	if !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), "duplicate artifact id 1") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
}
