package main

import (
	"errors"
	"testing"
)

// ACCOUNT-EXPORT-HARDEN: a copy is opened only from the file the user chose in the dialog of the host.
func TestACopyOpensOnlyByATicketOfTheDialog(t *testing.T) {
	a := &App{files: newFileTickets()}
	if _, err := a.AccountCopyOpen(`C:\Users\x\secret.fogacc`, "длинный пароль"); !errors.Is(err, errFileTicket) {
		t.Fatalf("a path of the page: %v, want errFileTicket", err)
	}
	other := a.files.issue(dropTarget("dm", "bob"), "/x/a.jpg")
	if _, err := a.AccountCopyOpen(other, "длинный пароль"); !errors.Is(err, errFileTicket) {
		t.Fatalf("a ticket of a file for sending: %v, want errFileTicket", err)
	}
	mine := a.files.issue(accountCopyTarget, "/x/copy.fogacc")
	// the ticket of the dialog is taken (and only once): with no node running the open stops after it
	if _, err := a.AccountCopyOpen(mine, "длинный пароль"); errors.Is(err, errFileTicket) {
		t.Fatalf("the ticket of the dialog was refused: %v", err)
	}
	if _, err := a.AccountCopyOpen(mine, "длинный пароль"); !errors.Is(err, errFileTicket) {
		t.Fatalf("a ticket used twice: %v, want errFileTicket", err)
	}
}
