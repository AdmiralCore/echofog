package chat

import (
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

func TestALetterToAMemberMayAnnounceARoom(t *testing.T) {
	call := func(body string) *chatpb.PersonalMessageProto {
		return &chatpb.PersonalMessageProto{Metadata: "fogcall2:" + body}
	}
	for _, k := range []string{"call", "alive", "enter"} {
		if !spaceMail(call(`{"v":1,"k":"` + k + `","g":"g","r":"r"}`)) {
			t.Errorf("%s of a room was refused", k)
		}
	}
	for _, body := range []string{`{"v":1,"k":"call","g":"g"}`, `{"v":1,"k":"alive","g":"g","r":""}`, `{"v":1,"k":"end","g":"g","r":"r"}`,
		`{"v":1,"k":"throw","g":"g","r":"r"}`, `{"v":1,"K":"alive","g":"g","r":"r"}`, `nonsense`} {
		if spaceMail(call(body)) {
			t.Errorf("%s was taken", body)
		}
	}
	with := call(`{"v":1,"k":"alive","g":"g","r":"r"}`)
	with.ConvEvent = []byte{1}
	if spaceMail(with) {
		t.Error("an announcement with an event")
	}
	if spaceMail(&chatpb.PersonalMessageProto{Metadata: `other:{"k":"alive","r":"r"}`}) {
		t.Error("metadata of another kind")
	}
}
