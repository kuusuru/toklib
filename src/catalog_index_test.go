package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestCatalogShelfQueriesUseIndexes proves the additive shelf indexes are actually chosen
// by SQLite for the exact SQL HomeData runs, on a store migrated from scratch. Without the
// indexes each of these queries scans every catalog row and sorts in a temp B-tree.
func TestCatalogShelfQueriesUseIndexes(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/shelf.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO drama_catalog(id,title,data,sources,rank,views,label_new,first_seen,last_seen,updated_at,release_at,episodes) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	blob := `{"id":"x","title":"A drama","description":"` + strings.Repeat("long synopsis ", 40) + `"}`
	for i := 0; i < 1200; i++ {
		rank := 0
		if i%3 == 0 {
			rank = i + 1
		}
		release := 0
		if i%2 == 0 {
			release = 1700000000 + i
		}
		if _, err := stmt.Exec(fmt.Sprintf("77%017d", i), fmt.Sprintf("Drama %d", i), blob, "theme:9", rank, 100000-i, i%5, 1700000000, 1700000000, 1700000000, release, 40+(i%80)); err != nil {
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		sql  string
		want string
		args []any
	}{
		{"CatalogSample", catalogSampleSQL, "idx_drama_catalog_sample_order", []any{400}},
		{"CatalogNew", catalogNewSQL, "idx_drama_catalog_new_order", []any{12}},
		{"CatalogCentury", catalogCenturySQL, "idx_drama_catalog_century", []any{centuryEpisodes, 12}},
	}
	for _, c := range cases {
		rows, err := st.db.Query("EXPLAIN QUERY PLAN "+c.sql, c.args...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		joined := strings.Join(plan, " -> ")
		t.Logf("%s: %s", c.name, joined)
		if !strings.Contains(joined, "USING INDEX "+c.want) {
			t.Fatalf("%s plan = %q, want it to use %s", c.name, joined, c.want)
		}
	}
}
