package app_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// The window tells a server's link from a person's by the role of the card.
func TestPreviewSaysWhenTheCardIsOfAServer(t *testing.T) {
	r := newRig(t, app.ModePublic)
	for url, role := range map[string]uint32{contactURL: objects.RoleUser, inviteURL: objects.RoleServer} {
		r.ln.preview[url] = &links.Preview{Kind: r.ln.preview[url].Kind, Node: nid(7), Device: nid(8), NotAfter: testNow,
			Card: &objects.Card{Body: &pb.NodeCard{Role: role}}}
	}
	person, err := r.a.Preview(contactURL)
	if err != nil || person.Server {
		t.Fatalf("a person: %+v %v", person, err)
	}
	server, err := r.a.Preview(inviteURL)
	if err != nil || !server.Server {
		t.Fatalf("a server: %+v %v", server, err)
	}
}
