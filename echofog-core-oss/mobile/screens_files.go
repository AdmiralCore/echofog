package mobile

import "github.com/echofog/echofog-core/pkg/dto"

// Files on the phone (E19-PHONE-FILES-1a).

// fileMethods are the names of the page that answer about file transfers.
func (i *instance) fileMethods() map[string]any { return map[string]any{} }

// phoneTransfer is a transfer as the page may see it.
func phoneTransfer(t dto.FileTransferDTO) dto.FileTransferDTO { return t }

// fileEvent is the signal of a changed transfer.
func fileEvent(id string) string { return "" }
