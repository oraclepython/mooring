// Command gen writes the next numbered migration file from the ent schema.
//
// It replays the existing migrations on an empty in-memory SQLite database,
// diffs the result against the ent schema with the Atlas Go library, and
// writes any difference as NNNN_<name>.sql. It is a development tool; run it
// through go generate in internal/store after changing the schema.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"text/template"

	"ariga.io/atlas/sql/migrate"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	entmigrate "github.com/oraclepython/mooring/internal/store/ent/migrate"
	_ "modernc.org/sqlite"
)

var numbered = regexp.MustCompile(`^(\d{4})_.*\.sql$`)

func main() {
	dir := flag.String("dir", "migrations", "migration directory")
	name := flag.String("name", "schema", "name suffix of the new migration")
	flag.Parse()
	if err := run(context.Background(), *dir, *name); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, path, name string) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	next := 1
	for _, e := range entries {
		if m := numbered.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			next = max(next, n+1)
		}
	}
	dir, err := migrate.NewLocalDir(path)
	if err != nil {
		return err
	}
	f, err := migrate.NewTemplateFormatter(
		template.Must(template.New("name").Parse(`{{ .Name }}.sql`)),
		template.Must(template.New("sql").Parse(
			`{{ range .Changes }}{{ with .Comment }}-- {{ println . }}{{ end }}{{ printf "%s;\n" .Cmd }}{{ end }}`)),
	)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:gen?mode=memory&_pragma=foreign_keys(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, err := schema.NewMigrate(entsql.OpenDB(dialect.SQLite, db),
		schema.WithDir(dir),
		schema.WithMigrationMode(schema.ModeReplay),
		schema.WithDialect(dialect.SQLite),
		schema.WithFormatter(f),
	)
	if err != nil {
		return err
	}
	return m.NamedDiff(ctx, fmt.Sprintf("%04d_%s", next, name), entmigrate.Tables...)
}
