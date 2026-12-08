package servernode

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
)

const takeoverFlag = "confirm-wipe-other-devices"

// Takeover makes the restored server in dataDir the primary device of its account: the list holds it alone, every
// device that was there before is removed. The node must not be running.
func Takeover(ctx context.Context, dataDir string) error {
	s, err := Open(ctx, dataDir, nil)
	if err != nil {
		return err
	}
	if !s.restored {
		err = errors.New("this profile was not made by `v2 restore`: there is nothing to take over")
	} else {
		err = s.rt.ResetDevices()
	}
	return errors.Join(err, s.Close(ctx))
}

// cmdTakeover is `v2 takeover`. A server has no screen to confirm on: the flag is the confirmation.
func cmdTakeover(args []string, env func(string) string, out io.Writer) error {
	fs := flag.NewFlagSet("takeover", flag.ContinueOnError)
	data := dataFlag(fs, env)
	confirmed := fs.Bool(takeoverFlag, false, "disconnect every other device of the account")
	langFlag := fs.String("lang", "", "ru or en")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError{fmt.Errorf("unexpected arguments: %v", pos)}
	}
	if err := needData(*data); err != nil {
		return err
	}
	lang := langOf(*langFlag, env)
	fmt.Fprintln(out, tr(lang,
		"Эта нода станет основным устройством аккаунта. Все остальные устройства аккаунта будут отключены, копии переписки на них будут стёрты. Только когда прежнее основное устройство потеряно.",
		"This node becomes the primary device of the account. Every other device of the account is disconnected, and the copies of the conversations on them are erased. Only when the old primary device is gone."))
	if !*confirmed {
		return usageError{fmt.Errorf("nothing was done; to go on, add --%s", takeoverFlag)}
	}
	if err := Takeover(context.Background(), *data); err != nil {
		return err
	}
	fmt.Fprintln(out, tr(lang, "Готово. Запуск: echofog-node v2 run", "Done. Start it with: echofog-node v2 run"))
	return nil
}
