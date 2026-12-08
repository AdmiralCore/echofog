package mobile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// commandTimeout bounds one command; the app layer's calls dial the network.
const commandTimeout = 30 * time.Second

var errNotStarted = errors.New("mobile: not started")

// errCommandPanic stands for a command that panicked.
var errCommandPanic = errors.New("mobile: the command failed")

// callHook runs inside use, once the instance is held; a test puts a Stop there.
var callHook func()

// use returns the running instance held against Stop, and the function that lets it go. Stop waits
// for every holder; a call that comes after Stop began gets an error, never a closed store.
func use() (*instance, func(), error) {
	mu.Lock()
	inst := cur
	mu.Unlock()
	if inst == nil {
		return nil, nil, errNotStarted
	}
	inst.life.RLock()
	if inst.closed {
		inst.life.RUnlock()
		return nil, nil, errNotStarted
	}
	if callHook != nil {
		callHook()
	}
	return inst, inst.life.RUnlock, nil
}

// Call runs one command of the app layer and returns its result as JSON.
//
// When argsJSON is one JSON object (or empty), command is one of the named commands listed in
// commands; a field a command does not know is an error. When argsJSON is a JSON array, command is
// a method of the allow list of the screens and the array holds its arguments in order
// (internal/bridge); a name that is not listed is refused. A panic becomes an error.
func Call(command, argsJSON string) (out string, err error) {
	inst, release, err := use()
	if err != nil {
		return "", err
	}
	defer release()
	// A panic that leaves an exported function ends the app's process. Its value may hold what the
	// arguments held, so it is not repeated.
	defer func() {
		if recover() != nil {
			out, err = "", fmt.Errorf("%w: %.64q", errCommandPanic, command)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if strings.HasPrefix(strings.TrimSpace(argsJSON), "[") {
		b, err := inst.methods.Call(ctx, command, []byte(argsJSON))
		return string(b), coded(err) // the window's calls
	}
	fn, ok := commands[command]
	if !ok {
		return "", fmt.Errorf("mobile: unknown command %q", command)
	}
	if argsJSON == "" {
		argsJSON = "{}"
	}
	res, err := fn(ctx, inst, []byte(argsJSON))
	if err != nil {
		return "", err
	}
	if res == nil {
		res = struct{}{}
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "", fmt.Errorf("mobile: result: %w", err)
	}
	return string(b), nil
}

// NetworkChanged tells the core that the device's network changed (ConnectivityManager,
// NWPathMonitor). The core asks the LocalAddrs callback again, forgets what it learned about the old
// network and moves live sessions to the new paths.
func NetworkChanged() error {
	inst, release, err := use()
	if err != nil {
		return err
	}
	defer release()
	addrs := inst.rt.RefreshLocalAddrs()
	text := make([]string, 0, len(addrs))
	for _, a := range addrs {
		text = append(text, a.String())
	}
	sort.Strings(text)
	sum := sha256.Sum256([]byte(fmt.Sprint(text)))
	inst.rt.SetNetworkID("mobile-" + hex.EncodeToString(sum[:6]))
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	err = inst.keeper.NetworkChanged(ctx) // the sessions move, and the keeper looks at once
	// Sessions that did not survive are not rebuilt here. The mailbox dials the relays of its
	// queues again now, not after the pause its failures on the old network led to.
	mailboxOf(inst).WakeMailbox()
	inst.pokeNearby()
	return err
}

// Background tells the core the app's lifecycle state: "foreground", "standby"
// (screen off, service on: long poll and a slow keepalive), "limited" or "suspended"
// (platforms.md section 2). A return from limited or suspended makes the mailbox fetch at once.
func Background(state string) error {
	inst, release, err := use()
	if err != nil {
		return err
	}
	defer release()
	return inst.setState(node.Background(state))
}

// LowPower tells the core that the device started or stopped saving power (PowerManager's power save mode): the
// start configuration says only how it was then. Nearby contacts are not looked for while it saves.
func LowPower(on bool) error {
	inst, release, err := use()
	if err != nil {
		return err
	}
	defer release()
	inst.rt.SetLowPower(on)
	return nil
}

type command func(ctx context.Context, i *instance, raw []byte) (any, error)

// decode reads the arguments of a command; unknown fields are refused.
func decode(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("mobile: arguments: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("mobile: arguments: something follows the object")
	}
	return nil
}

type none struct{}

type nodeArg struct {
	Node string `json:"node"`
}

type textArg struct {
	Text string `json:"text"`
}

type refArg struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Channel string `json:"channel"`
}

func (r refArg) ref() app.ChatRef { return app.ChatRef{Kind: r.Kind, ID: r.ID, Channel: r.Channel} }

// commands are the domain commands of the binding. Results are the app layer's own types as JSON
// (Go field names).
var commands = map[string]command{
	"file_send":      fileSend,
	"album_send":     albumSend,
	"file_path":      filePath,
	"export_path":    exportPath,
	"account_export": accountExport,
	"self": func(_ context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		nd, dv := i.account.NodeID(), i.device.ID()
		return map[string]string{"node": hex.EncodeToString(nd[:]), "device": hex.EncodeToString(dv[:])}, nil
	},
	"status": func(_ context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		return i.app.NetStatus(), nil
	},
	"report": func(_ context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		return map[string]string{"text": i.app.Report()}, nil
	},
	"contacts": func(_ context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		cs, err := i.app.Contacts()
		if cs == nil {
			cs = []app.Contact{}
		}
		return cs, err
	},
	"set_alias": func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a struct {
			Node  string `json:"node"`
			Alias string `json:"alias"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return nil, i.app.SetAlias(a.Node, a.Alias)
	},
	"delete_contact": func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a nodeArg
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return nil, i.app.DeleteContact(a.Node)
	},
	"block": func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a nodeArg
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return nil, i.app.Block(a.Node)
	},
	"unblock": func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a nodeArg
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return nil, i.app.Unblock(a.Node)
	},
	"link_preview": func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a textArg
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return i.app.Preview(a.Text)
	},
	"add_by_link": func(ctx context.Context, i *instance, raw []byte) (any, error) {
		var a textArg
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return i.app.AddByLink(ctx, a.Text)
	},
	"access": func(ctx context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		return i.app.AccessStatus(ctx)
	},
	"conversations": func(_ context.Context, i *instance, raw []byte) (any, error) {
		if err := decode(raw, &none{}); err != nil {
			return nil, err
		}
		cs, err := i.app.Conversations()
		if cs == nil {
			cs = []app.ConvEntry{}
		}
		return cs, err
	},
	"chat_history": func(ctx context.Context, i *instance, raw []byte) (any, error) {
		var a struct {
			Ref    refArg `json:"ref"`
			Cursor string `json:"cursor"`
			Limit  int    `json:"limit"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return i.app.ChatHistory(ctx, a.Ref.ref(), a.Cursor, a.Limit)
	},
	"chat_send": func(ctx context.Context, i *instance, raw []byte) (any, error) {
		var a struct {
			Ref     refArg `json:"ref"`
			Text    string `json:"text"`
			ReplyTo string `json:"reply_to"`
			Thread  string `json:"thread"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return i.app.ChatSend(ctx, a.Ref.ref(), app.SendReq{Text: a.Text, ReplyTo: a.ReplyTo, Thread: a.Thread})
	},
}
