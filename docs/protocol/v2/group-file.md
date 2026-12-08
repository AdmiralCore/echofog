# Group file (.fogzip)

Status: normative for the local group file of protocol 2. It is **not a wire format**: nothing of it
goes to another node as a message. A member hands the file to a newcomer instead of, or together
with, an invitation link.

## 1. What the file is

A group file holds one invitation to the group and the signed events of its conversation log
(members, roles, channels, threads, messages; not the posted files). Importing joins the group by the
invitation inside, exactly as the link does, and takes every event in as history, weighed as one a
member sends by sync: an event with a bad signature, a changed one, or one nobody in the group may
write is dropped. Every event stays signed by its author, so whoever passes the file on cannot change
or add anything. The file cannot let the newcomer in: the group's members decide that, as with a
link.

## 2. Formats and versions

The magic at the start of the file is the version of its format, not a field inside it. The JSON
document is the same in both versions.

### 2.1 With a password — `FOGZIP2`

```
"FOGZIP2\n" | salt (16) | nonce (24) | XChaCha20-Poly1305(gzip(JSON))
```

The key is `Argon2id(password, salt)` with time cost 3, memory 64 MiB, parallelism 4 and a 32-byte
output; the additional authenticated data is `"FOGZIP2\n"`.

Any non-empty password is a password. There is no minimum length and no complexity rule: one
character is valid. The password is not stored in the file.

### 2.2 Without a password — `FOGZIP3`

```
"FOGZIP3\n" | group key (32) | salt (16) | nonce (24) | XChaCha20-Poly1305(gzip(JSON))
```

The group key is the canonical genesis digest of the group (`CanonicalHash` of its genesis manifest,
32 bytes), written in clear so the reader can derive the key before it can read the document. The key
is `Argon2id(group key, salt)` with the same parameters; the additional authenticated data is
`"FOGZIP3\n" ‖ group key`.

An **empty password is the explicit flag of this version**: the file is sealed with the group's key,
not with a password, and anybody who has the file opens it. The group key is also no secret beyond the
file: the genesis it is the digest of travels in every invitation link of the group
([group-invite.md](group-invite.md)), so whoever has ever had any link of the group can open such a
file. The reader does not need a password for a `FOGZIP3` file and MUST ignore one if it is typed.

### 2.3 The document

```json
{ "v": 2, "title": "…", "invite": "echofog-group:2:…", "at": 1730000000, "events": ["…"] }
```

`v` is 2 for both versions above. `invite` is a group invitation in the app's form. Limits: events of
one file ≤ 32 MiB before sealing, the file ≤ 48 MiB, the unpacked JSON ≤ 96 MiB, at most 200 000
events.

## 3. Reading

A file that starts with `FOGZIP1\n` is the file of v1, another format: it is refused as "made by
another version". A file of an unknown `FOGZIP…` version is refused the same way. A file that is not a
group file, is truncated, or is opened with a wrong password gives one and the same refusal, so it
does not tell which of the three happened.

Reading a `FOGZIP2` file with an empty password is a wrong password (new files with no password use
`FOGZIP3`). Reading a `FOGZIP3` file with any password, empty or not, opens it.

## 4. Compatibility

Both versions carry `v = 2` and the same document. Files written before this format existed
(`FOGZIP2` with a password) are read as before. A build that predates `FOGZIP3` refuses it as a file
of another version, which is the honest answer: it cannot open it.
