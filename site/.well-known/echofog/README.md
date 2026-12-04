# Signed entry list

The app asks this folder for `entries.bin` (docs/protocol/v2/bootstrap-list.md section 4). No list is here yet.

The project owner makes it offline, with a list key that is kept outside git:

    efv2-release keygen --out <outside git>/list1
    efv2-release bootstrap-sign --list <outside git>/entries.txt --key <outside git>/list1.key \
        --seq <greater than the last> --not-after <unix seconds> --out entries.bin
    efv2-release bootstrap-verify --keys <public key> entries.bin

The same public keys go into the release build (section 6). Putting `entries.bin` here publishes the addresses in it;
that is a separate decision of the owner, and the site is deployed only by that decision.
