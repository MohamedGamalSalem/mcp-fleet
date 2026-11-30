package agent

import (
	"context"
	"strings"
	"testing"
)

func TestStdinApprover(t *testing.T) {
	var out strings.Builder
	a := &StdinApprover{In: strings.NewReader("approve abc\n"), Out: &out}
	if err := a.Approve(context.Background(), Request{ID: "abc", Tool: "write_file", Detail: "path"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "approve abc") {
		t.Fatalf("prompt %q", out.String())
	}

	a.In = strings.NewReader("deny abc\n")
	if err := a.Approve(context.Background(), Request{ID: "abc", Tool: "write_file"}); err == nil {
		t.Fatal("deny was accepted")
	}
}
