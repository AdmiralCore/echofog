# Event clock: dates ahead and writes after a removal

One rule for every kind of event in a conversation log (messages, edits, reactions, poll votes, pins, and the rest).
The date and the Lamport number of an event are its author's word; this is how a log weighs them.

## 1. A date ahead of this clock waits

An event written by someone else whose own date is later than this device's clock plus **5 minutes** (`maxFutureSkewMs`)
is **kept without effect** (the sequence moves on, so sync does not offer it again) and counts once the clock reaches
its date minus the skew. Until then it is not shown and changes nothing. It is not dropped for good: the clock that is
wrong may be ours.

- The device notes the earliest such moment (`FutureDue`); a read looks at it, and when it has come, the log is rebuilt
  and the waiting events are weighed again. A rebuild (after a membership change, or at start) weighs them again too.
- My own events are never held; neither is a replay of the log's own history.
- Exceptions, each with its own rule of time: a membership event is weighed by its place in the chains (§2); a pixel
  by the rule of its wall (`pixelwall.md`: a date ahead of the members is refused once they have written after it).
- The mark is kept in memory; after a restart a waiting event is released by the next sync or rebuild.

## 2. Writes after a removal do not count

An event of an author who was banned or has left, written **without knowing** of that membership event (its chain does
not include it) and placed before it by a low Lamport number, does not count: the same for every kind. This is the
causal cut of a removed member (`cutoff.go`): what the author had seen when they were removed stands; what comes after
is kept without effect. It is decided by the chains alone, so two devices that got the events in a different order end
with the same log.

The date is **not** part of this test. "The date is not later than the ban's" would be forgeable both ways, and would
drop the events of an honest author whose clock is behind. The chain is the proof; the date is only a hint (§1).
