# Broadcast channel

A text channel of a space can be a **broadcast channel**: a feed of posts. It adds no event and no right: it is a read-only
channel (only those who may manage the group post; everybody else reads, reacts and comments under a post) with its own look.

- **Descriptor.** `ChannelBody.broadcast = 13` (bool). Set on a text channel only; on a voice room or a category it is ignored.
  A broadcast channel is always read-only: the writer sets `read_only` with it (older readers, which skip field 13, keep the
  channel read-only), and a reader that finds `broadcast` sets it too.
- **Rights** are those of `read_only` (`channels.md`): a post needs `Manage`; a comment (a message with a thread) needs `Send`;
  a reaction needs `React`. Overrides of the channel apply as for any channel.
- **Type change.** A manager rewrites the channel entry with or without `broadcast`; last writer wins as for every channel
  field. Turning it off leaves `read_only` as the entry says (the window offers both switches).
- **Look.** Posts are shown one by one, larger, without grouping by author; readers get no input field, only reactions and the
  comment thread of a post. No view counter is kept (privacy).
- **Subscribing** is being in the space plus the channel's notification rule (rule inheritance of the notification settings);
  a broadcast channel notifies for every post by default.
- **Forward.** A post forwarded to another chat carries `fwd.from` = the channel's name (not the admin who typed it)
  ([forward.md](forward.md)); the card names no chat ID.
