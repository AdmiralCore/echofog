package identity

// The second signature of a device list (objects.md §6). The account key is on every device of the account; which of
// them made a list is said by the device key.

import (
	"bytes"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// SignDeviceList finishes draft, a list made from known (nil: none) by one of the Issue, Renew, Number or Reset calls,
// as signed by dev. It carries added_seq and the chain of known on, records a takeover (the draft has a newer reset) or
// a handover (dev was the primary device of known and the draft names another), and adds the signature of dev.
func (a *Account) SignDeviceList(draft []byte, known *objects.DeviceList, dev *Device) ([]byte, error) {
	d, err := objects.VerifyKeptDeviceList(draft)
	if err != nil {
		return nil, err
	}
	body := proto.Clone(d.Body).(*pb.DeviceList)
	seq := d.Env.Seq
	var reset uint64
	var primary []byte
	body.Chain = nil
	if known != nil {
		body.Chain = append(body.Chain, known.Body.GetChain()...)
		reset, primary = known.ResetSeq(), known.Primary()
	}
	for _, e := range body.Devices {
		e.AddedSeq = seq
		if known == nil {
			continue
		}
		for _, old := range known.Devices() {
			if bytes.Equal(old.GetKey(), e.GetKey()) && old.GetAddedSeq() != 0 {
				e.AddedSeq = old.GetAddedSeq()
			}
		}
	}
	var entry *pb.ChainEntry
	switch {
	case body.ResetSeq > reset:
		entry = &pb.ChainEntry{Kind: objects.ChainTakeover, Seq: seq, To: dev.Public()}
		body.ResetSeq = seq
	case primary != nil && bytes.Equal(primary, dev.Public()) && !bytes.Equal(d.Primary(), primary):
		entry = &pb.ChainEntry{Kind: objects.ChainHandover, Seq: seq, From: dev.Public(), To: d.Primary()}
	}
	if entry != nil {
		if entry.Sig, err = dev.Sign(objects.ChainSignedBytes(d.NodeID, entry)); err != nil {
			return nil, err
		}
		body.Chain = append(body.Chain, entry)
	}
	body.Chain = objects.TrimChain(body.Chain)
	body.By, body.BySig = dev.Public(), nil
	msg, err := objects.DeviceListByBytes(d.NodeID, seq, d.Env.NotAfter, body)
	if err != nil {
		return nil, err
	}
	if body.BySig, err = dev.Sign(msg); err != nil {
		return nil, err
	}
	var out []byte
	err = a.WithSigner(func(signer *keys.Signer) error {
		out, err = objects.SealDeviceList(signer, seq, d.Env.NotAfter, body)
		return err
	})
	return out, err
}
