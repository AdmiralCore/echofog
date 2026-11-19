package app

import "github.com/echofog/echofog-core/internal/v2/store"

// NewChatStatesKV is NewChatStates whose "delivered" marks survive a restart. (stub: the red commit of STORE-1)
func NewChatStatesKV(kv store.KV) *ChatStates { return NewChatStates() }
