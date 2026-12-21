package db

import (
	"reflect"
	"testing"
)

func TestInterleaveQuestionsTakesOnePerPaperInTurn(t *testing.T) {
	got := interleaveQuestions([][]string{
		{"a1", "a2", "a3"},
		{"b1"},
		{},
		{"c1", "c2"},
	})
	want := []string{"a1", "b1", "c1", "a2", "c2", "a3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("interleaveQuestions = %v, want %v", got, want)
	}
	if got := interleaveQuestions(nil); got != nil {
		t.Fatalf("interleaveQuestions(nil) = %v, want nil", got)
	}
}
