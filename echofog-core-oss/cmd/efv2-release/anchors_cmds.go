package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// releaseKeyEnv names the variable that holds the hex seed of a release key when no --key file is
// given: the key stays out of the command line and out of the repository.
const releaseKeyEnv = "EFV2_RELEASE_KEY"

// maxAnchorTerm is the longest term a list may be signed for.
const maxAnchorTerm = 2 * 366 * 24 * time.Hour

// cmdAnchors is `efv2-release anchors sign`: it signs the anchor list of a release.
func cmdAnchors(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "sign" {
		return errors.New("usage: efv2-release anchors sign --list FILE --seq N --not-after UNIX --out FILE [--key FILE | " + releaseKeyEnv + "]")
	}
	return cmdAnchorsSign(args[1:], stdout)
}

// cmdAnchorsSign signs the text list of anchors ("anchor NODE HS OPERATOR ASN ADDRESS...", the
// format of bootstrap/anchors.go) under the magic EFAL2, with a release key. The output is what a
// release build puts at internal/v2/bootstrap/release/anchors.bin before `go build`. A list that
// does not open under the key it was signed with is not written.
func cmdAnchorsSign(args []string, stdout io.Writer) error {
	fs := newFlags("anchors sign")
	list := fs.String("list", "", "text list of anchors")
	key := fs.String("key", "", "private key file of a release key (default: the hex seed in "+releaseKeyEnv+")")
	seq := fs.Uint64("seq", 0, "list sequence, newer than the applied one")
	notAfter := fs.Uint64("not-after", 0, "term of the list, unix seconds")
	out := fs.String("out", "", "signed list output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(fs, "list", "seq", "not-after", "out"); err != nil {
		return err
	}
	// the term is unix seconds: a past one, one in milliseconds or one years away is a slip
	now := time.Now()
	if *notAfter <= uint64(now.Unix()) || *notAfter > uint64(now.Add(maxAnchorTerm).Unix()) {
		return fmt.Errorf("--not-after %d is not within the next %d days (unix seconds)", *notAfter, int(maxAnchorTerm.Hours()/24))
	}
	info, err := os.Stat(*list)
	if err != nil {
		return err
	}
	if info.Size() > bootstrap.ListMaxBytes {
		return fmt.Errorf("the list is larger than %d bytes", bootstrap.ListMaxBytes)
	}
	text, err := os.ReadFile(*list)
	if err != nil {
		return err
	}
	var s *keys.Signer
	switch seed := os.Getenv(releaseKeyEnv); {
	case *key != "":
		s, err = loadSigner(*key)
	case seed != "":
		s, err = signerFromHex(seed)
	default:
		err = errors.New("no key: give --key FILE or set " + releaseKeyEnv)
	}
	if err != nil {
		return err
	}
	raw, err := bootstrap.SealAnchorList(s, *seq, *notAfter, string(text))
	if err != nil {
		return err
	}
	l, err := bootstrap.OpenAnchorList(raw, []keys.AKey{s.Public()}, time.Unix(0, 0))
	if err != nil {
		return fmt.Errorf("the list is not usable: %w", err)
	}
	if len(l.Anchors) == 0 {
		return errors.New("the list has no anchors")
	}
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "signed anchor list seq %d, %d anchors, until %d, by %s\n",
		*seq, len(l.Anchors), *notAfter, s.Public().Text())
	return err
}
