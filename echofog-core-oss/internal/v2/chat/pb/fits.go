package chatpb

// Fits says whether a PersonalMessageProto whose serialised form without a pad is n bytes long can
// be padded to a bucket, that is whether PadPersonal takes it.
func Fits(n int) bool { return true }
