package db

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type testModel struct {
	ID int64
}

func (testModel) TableName() string {
	return "test_models"
}

type testFilter struct{}

func TestBaseDAOFindAppliesOptions(t *testing.T) {
	dbConn, output := newDryRunDB(t)

	dao := NewBaseDAO[testModel, testFilter](dbConn)
	if _, err := dao.Find(context.Background(), &testFilter{}, WithOrder("-id", nil), WithPaging(2, 10)); err != nil {
		t.Fatal(err)
	}
	query := output.String()
	for _, want := range []string{"ORDER BY `id` DESC", "LIMIT 10 OFFSET 10"} {
		if !strings.Contains(query, want) {
			t.Fatalf("query log = %q, want it to contain %q", query, want)
		}
	}
}

func TestBaseDAOCountWithRawUsesSubquery(t *testing.T) {
	dbConn, output := newDryRunDB(t)

	dao := NewBaseDAO[testModel, testFilter](dbConn)
	rawSQL := "SELECT test_models.* FROM test_models LEFT JOIN related ON related.model_id = test_models.id GROUP BY test_models.id"
	if _, err := dao.Count(context.Background(), nil, WithRaw(rawSQL)); err != nil {
		t.Fatal(err)
	}
	query := output.String()
	if want := "SELECT count(*) FROM (" + rawSQL + ") AS raw_query"; !strings.Contains(query, want) {
		t.Fatalf("query log = %q, want it to contain %q", query, want)
	}
}

func TestBaseDAOFindWithRawAppliesPaging(t *testing.T) {
	dbConn, output := newDryRunDB(t)

	dao := NewBaseDAO[testModel, testFilter](dbConn)
	if _, err := dao.Find(context.Background(), nil, WithRaw("SELECT * FROM test_models"), WithPaging(2, 10)); err != nil {
		t.Fatal(err)
	}
	query := output.String()
	for _, want := range []string{"FROM (SELECT * FROM test_models) AS raw_query", "LIMIT 10 OFFSET 10"} {
		if !strings.Contains(query, want) {
			t.Fatalf("query log = %q, want it to contain %q", query, want)
		}
	}
}

func newDryRunDB(t *testing.T) (*gorm.DB, *bytes.Buffer) {
	t.Helper()

	var output bytes.Buffer
	dbConn, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		Logger: logger.New(log.New(&output, "", 0), logger.Config{
			LogLevel: logger.Info,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return dbConn, &output
}
