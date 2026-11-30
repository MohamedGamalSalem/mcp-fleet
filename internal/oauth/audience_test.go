package oauth

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func TestAudienceMatch(t *testing.T) {
	resource := "http://127.0.0.1:8787/mcp"
	if !oauthex.MatchesResource([]string{resource}, resource) {
		t.Fatal("identical resource")
	}
	if !oauthex.MatchesResource([]string{resource + "/"}, resource) {
		t.Fatal("trailing slash should match")
	}
	if oauthex.MatchesResource([]string{"http://127.0.0.1:8787/other"}, resource) {
		t.Fatal("different path matched")
	}
	if oauthex.MatchesResource(nil, resource) {
		t.Fatal("empty audience matched")
	}
}
