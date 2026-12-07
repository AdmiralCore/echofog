package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/echofog/echofog-core/internal/config"
	api "github.com/echofog/echofog-core/pkg/api/node"
)

const takeoverFlag = "confirm-wipe-other-devices"

const takeoverWarning = `This makes this node the primary device of the account.
Every other device of the account is disconnected, and the copies of the conversations on them are erased.
Do it only when the old primary device is gone.`

// takeoverCmd takes the account over on a node restored from the phrase (without it such a node signs no device
// list). There is no screen to confirm on: the flag is the confirmation. The node must not be running.
func takeoverCmd(args []string) int {
	f := flag.NewFlagSet("takeover", flag.ExitOnError)
	var k keyFlags
	k.register(f)
	confirmed := f.Bool(takeoverFlag, false, "yes: disconnect every other device of the account and erase their copies")
	f.Usage = func() {
		fmt.Fprintln(f.Output(), "Usage: echofog-node takeover --"+takeoverFlag+" [flags]\n\n"+takeoverWarning+"\nStop the node first.")
		f.PrintDefaults()
	}
	_ = f.Parse(args)

	fmt.Println(takeoverWarning)
	if !*confirmed {
		fmt.Fprintln(os.Stderr, "Nothing was done. To go on, run: echofog-node takeover --"+takeoverFlag)
		return 2
	}
	if err := takeOver(k); err != nil {
		fmt.Fprintln(os.Stderr, "cannot take the account over:", err)
		return 1
	}
	fmt.Println("Done: this profile is the primary device of the account.")
	return 0
}

func takeOver(k keyFlags) error {
	n, pass, err := k.newNode()
	if err != nil {
		return err
	}
	n.Cfg.Protocol = config.ProtocolV2 // the device list is protocol 2's, whatever the environment says
	h := api.NewNodeApi(n)
	defer h.StopNode()
	if !n.IsRegistered() {
		return fmt.Errorf("no identity in %s: restore it with \"echofog-node restore\"", k.dataDir)
	}
	if err := h.Login(pass); err != nil {
		return fmt.Errorf("login failed: %w", err)
	}
	if err := h.StartNode(); err != nil {
		return err
	}
	return h.TakeOverAccount(pass)
}
