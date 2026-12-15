package main

import (
	"flag"
	"testing"
)

func TestStringListRepeats(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	var b stringList
	fs.Var(&b, "bookmark", "")
	if err := fs.Parse([]string{"-bookmark", "a", "-bookmark", "b"}); err != nil {
		t.Fatal(err)
	}
	if len(b) != 2 || b[0] != "a" || b[1] != "b" {
		t.Fatalf("got %v", b)
	}
	if b.String() != "a, b" {
		t.Fatalf("String = %q", b.String())
	}
}
