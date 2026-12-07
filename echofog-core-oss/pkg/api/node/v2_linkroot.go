package node

// v2LinkRoot gives the device link the root of the account's key tree: the key and the chain code the desktop profile keeps,
// 64 bytes, as a linked profile takes them (Node.RecoverFromRoot). The app asks for it only after the person's "yes" and wipes
// it. A locked identity gives an error.
func (n *NodeApi) v2LinkRoot() ([]byte, error) {
	key, chain, err := n.node.V2Master()
	if err != nil {
		return nil, err
	}
	defer zero(key)
	defer zero(chain)
	return append(append(make([]byte, 0, len(key)+len(chain)), key...), chain...), nil
}
