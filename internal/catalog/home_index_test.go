package catalog

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestHomeLatestQueryUsesDelDateIndex(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/h.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(SchemaBase); err != nil {
		t.Fatal(err)
	}
	if err := EnsureV2Schema(db); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`EXPLAIN QUERY PLAN
		select i.public_id, i.title, i.num, i.date_created, l.name as lib
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and i.has_poster=1 and i.date_created>=?
		order by i.date_created desc limit 400`, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	joined := strings.Join(plan, " | ")
	if !strings.Contains(joined, "idx_cat_item_del_date") {
		t.Fatalf("home latest query does not use idx_cat_item_del_date: %s", joined)
	}
}
