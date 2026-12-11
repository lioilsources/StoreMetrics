package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRatingCountries(t *testing.T) {
	t.Setenv("RATINGS_COUNTRIES", " CZ, sk,,usa,de ")
	if got := ratingCountries(); !slices.Equal(got, []string{"cz", "sk", "de"}) {
		t.Fatalf("got %v", got)
	}
	t.Setenv("RATINGS_COUNTRIES", "")
	if got := ratingCountries(); len(got) != 5 {
		t.Fatalf("default: %v", got)
	}
}

type fakeQ struct{ sqls []string }

func (f *fakeQ) Query(_ context.Context, sql string, args ...any) ([]string, [][]any, error) {
	f.sqls = append(f.sqls, sql)
	return []string{"appka", "★"}, [][]any{{"kirian", int64(5)}}, nil
}

func TestRatingsReport(t *testing.T) {
	q := &fakeQ{}
	var b bytes.Buffer
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	if err := ratingsReport(context.Background(), q, &b, now.AddDate(0, 0, -30), now); err != nil {
		t.Fatal(err)
	}
	md := b.String()
	for _, want := range []string{"Recenze od 2026-11-11", "## Poslední hodnocení", "## Recenze", "| kirian | 5 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
	if len(q.sqls) != 2 || !strings.Contains(q.sqls[0], "ratings_daily") || !strings.Contains(q.sqls[1], "FROM reviews") {
		t.Errorf("queries: %v", q.sqls)
	}
}
