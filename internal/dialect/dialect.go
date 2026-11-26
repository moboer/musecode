// Package dialect is AD-03(a): PostgreSQL is the single target DB, and all
// dialect-specific SQL (pagination, upsert, DDL) is funnelled here so a
// second dialect can be added without touching business code.
package dialect

import "fmt"

type Dialect interface {
	Name() string
	Paginate(page, size int) string
	Upsert(table string, cols []string, conflict string) string
}

type Postgres struct{}

func (Postgres) Name() string { return "postgres" }

// Paginate renders LIMIT/OFFSET with 1-based page numbers.
func (Postgres) Paginate(page, size int) string {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	return fmt.Sprintf("LIMIT %d OFFSET %d", size, (page-1)*size)
}

func (Postgres) Upsert(table string, cols []string, conflict string) string {
	placeholders := ""
	updates := ""
	for i, c := range cols {
		if i > 0 {
			placeholders += ", "
			updates += ", "
		}
		placeholders += fmt.Sprintf("$%d", i+1)
		updates += fmt.Sprintf("%s = EXCLUDED.%s", c, c)
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s) ON CONFLICT (%s) DO UPDATE SET %s",
		table, join(cols), placeholders, conflict, updates)
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ", "
		}
		out += v
	}
	return out
}
