// Package rewind keeps what a viewer of a stream received, for going back in it and for cutting a
// clip: a ring of RTP packets bounded by the memory it holds, cut into groups of pictures that begin
// at a key picture. It never decodes anything; the browser still does that, from the same packets.
//
// It is a desktop piece: the media bridge that plays a replay exists only there, so on mobile the
// package is empty and nothing that imports it is built.
package rewind
