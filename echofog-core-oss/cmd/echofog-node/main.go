// Command echofog-node runs a headless EchoFog node: a relay and DHT member that can also share its
// Internet connection as a paid or free exit. It is what you run on a server.
//
//	echofog-node init                 create a new identity and show its recovery phrase
//	echofog-node restore              restore an identity from its recovery phrase
//	echofog-node takeover             make a restored node the primary device of the account
//	echofog-node run [flags]          start the node (the default command)
//	echofog-node v2 <command>         the protocol v2 server node (init, run, status, invite, rotate-keys)
//	echofog-node status               what a running node does: peers, relayed traffic, earnings
//	echofog-node wallet               the TON wallet of a running node
//	echofog-node invite               the invitation link of a running node
//	echofog-node pass                 personal invitation links with a term (a hidden node)
//	echofog-node clean                drop what the node learned from the network (stopped node)
//	echofog-node camouflage           find real sites next to this server for the node to imitate
//	echofog-node version
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/servernode"
	api "github.com/echofog/echofog-core/pkg/api/node"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `EchoFog node %s

Usage:
  echofog-node <command> [flags]

Commands:
  init      create a new identity and print its recovery phrase
  restore   restore an identity from its recovery phrase (asks for it, or --mnemonic-file)
  takeover  make a restored node the primary device, when the old one is gone (disconnects the others)
  run       start the node: DHT, relay for others, optionally an exit (default command)
  v2        the protocol v2 server node: "echofog-node v2 help"
  status    show what the running node does: peers, relayed traffic, exit earnings, wallet
  wallet    show the TON wallet address and balance of the running node
  invite    print the invitation link of the running node (--list, --rotate, --remove, --new-secret)
  pass      personal links of a hidden node with a term, devices and traffic (list, new, extend, revoke)
  clean     drop stale network data (DHT records, known peers, ratings) of a stopped node
  camouflage  find real sites next to this server that the node can pretend to be
  version   print the version

Run "echofog-node <command> -h" for the flags of a command. Every flag can also be set with an
environment variable: --exit-price is ECHOFOG_EXIT_PRICE, --data-dir is ECHOFOG_DATA_DIR, and so on.
`

func main() {
	if len(os.Args) > 1 && os.Args[1] == api.TunHelperFlag {
		os.Exit(api.RunTunHelper(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == api.KillSwitchHelperFlag {
		os.Exit(api.RunKillSwitchHelper(os.Args[2:]))
	}
	servernode.BuildVersion = version
	servernode.FreeBytes = freeBytes
	cmd, args := "run", os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	if err := protocolGuard(cmd, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "echofog-node:", err)
		os.Exit(2)
	}
	switch cmd {
	case "v2":
		os.Exit(servernode.Main(args, os.Getenv, os.Stdout, os.Stderr))
	case "run":
		os.Exit(runCmd(args))
	case "init":
		os.Exit(initCmd(args))
	case "restore":
		os.Exit(restoreCmd(args))
	case "takeover":
		os.Exit(takeoverCmd(args))
	case "status":
		os.Exit(statusCmd(args, false))
	case "wallet":
		os.Exit(statusCmd(args, true))
	case "invite":
		os.Exit(inviteCmd(args))
	case "pass", "passes":
		os.Exit(passCmd(args))
	case "clean":
		os.Exit(cleanCmd(args))
	case "camouflage":
		os.Exit(camouflageCmd(args))
	case "version", "--version", "-version":
		fmt.Println("echofog-node", version)
	case "help", "-h", "--help":
		fmt.Printf(usage, version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
