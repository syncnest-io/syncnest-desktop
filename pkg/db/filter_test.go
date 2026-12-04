package db

import (
	"reflect"
	"testing"
)

func TestBuildQuery(t *testing.T) {
	type testFindFilter struct {
		ID       F[int64]
		IDs      F[[]int64] `gorm:"column:id"`
		Name     F[string]
		Status   F[int]
		Statuses F[[]int] `gorm:"column:status"`
	}

	filter := &testFindFilter{
		ID:       Eq(int64(1)),
		IDs:      In([]int64{1, 2, 3}),
		Name:     Like("test"),
		Status:   NotEq(1),
		Statuses: In([]int{1, 2, 3}),
	}
	query, args, err := BuildQuery(filter)
	if err != nil {
		t.Fatal(err)
	}
	wantQuery := "id = ? AND id IN (?) AND name LIKE ? AND status != ? AND status IN (?)"
	if query != wantQuery {
		t.Fatalf("query = %q, want %q", query, wantQuery)
	}
	wantArgs := []any{int64(1), []int64{1, 2, 3}, "test", 1, []int{1, 2, 3}}
	if !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("args = %#v, want %#v", args, wantArgs)
	}
}
