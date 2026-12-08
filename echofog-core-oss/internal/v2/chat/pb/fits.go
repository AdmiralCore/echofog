package chatpb

// Fits says whether a PersonalMessageProto whose serialised form without a pad is n bytes long can
// be padded to a bucket, that is whether PadPersonal takes it. Not every length below the last
// bucket does: a few are one byte short of a step of the pad's length.
func Fits(n int) bool {
	_, _, ok := bucketOf(n, Buckets)
	return ok
}
