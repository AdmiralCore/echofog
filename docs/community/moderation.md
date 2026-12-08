Русская версия: [moderation.ru.md](moderation.ru.md)

# Moderation, reports and unwanted content

EchoFog keeps no server copy of a community: a space lives in a signed log that every member
holds. So there is nothing on our side to read, scan or delete. This document says what we do
about illegal and unwanted content anyway, what we only appear to do, and where the limits are.
It is a policy for our official build and for the surfaces we publish — the catalog, invitation
pages, our own collections of communities and invitations (bootstrap and recommended lists), and
our advertising. "Bootstrap" here never means the network's bootstrap nodes: it is a collection of
communities and invitations that we publish. It is not a description of a mechanism inside the
network, and it is not a promise that a community is safe.

The policy has two layers, because they answer different questions. **Illegal content** is about
our surfaces and our legal duties, and it is not something a setting can switch off.
**Unwanted content** is about what a person chooses to see, and it is a set of subscriptions a
person can change. Mixing the two would either make a preference look like a legal duty or make a
legal duty look optional.

Some of what is described here is not built yet. Where that is so, the document says it plainly
rather than describing a feature as if it existed.

## What we do and what we do not do

| | We do | We do not do |
|---|---|---|
| Illegal content | Act on the surfaces we control after a report: delist, unpublish, stop recommending, revoke our own invitation link | Read, scan or decrypt content; keep our own hash databases; call a community criminal because it was delisted |
| Unwanted content | Default subscription lists, on by default, that anyone can turn off; any list can be published | Keep one global blocklist everyone must use; delete a community across the network for spam |
| Reports | Accept signed reports with limits, deadlines and an appeal | Promise to review every report; act on an unsigned claim; run a 24/7 emergency service |
| Forks | Apply the rules to our official build and our surfaces | Control a fork, its catalog, its invitations or its users' choices |
| 18+ communities | Keep them out of the pilot; later, list them only behind an age check | Verify age today; treat a self-declared date of birth as a check |

## 1. Illegal content

Illegal means criminal under the law that applies to us or to the community. Which law and which
offences is a question for a lawyer, not for this document; the categories are deliberately not
enumerated here. Child sexual abuse material (CSAM) is the case that shapes the rules: it is the
one where a wrong answer ends the project, and it is the one we can see least of.

**Our lever is what we publish, not what is inside a community.** We cannot see messages, files
or calls, and we do not pretend to. What we can do is stop pointing people at a community we have
reason to believe is used for illegal content:

- remove the community from our catalog and from any recommended or bootstrap list of communities
  and invitations that we publish;
- unpublish the invitation page we host for it;
- stop any advertising or promotion of it that we control;
- revoke the invitation links we issued or distributed ourselves;
- keep it in a "not listed" state, so that relisting needs a new review rather than a new upload.

Today most of this is manual: there is no in-app report button, and a public catalog may not exist
during the pilot (see [section 4](#4-admin-tools-the-product-and-our-catalog)).

A report for this layer names a public community — its ID, or an invitation link that we
published — a category, and the surface where the reporter saw it. A public link to the material
helps; the material itself is not requested and we prefer not to hold it. A report does not need
the reporter to be a member and does not need a real name: it needs a key (see
[section 3](#3-a-central-complaint-base-threats-and-limits)).

**What we do not do, in this layer or any other:**

- no scanning of encrypted content on the device, and no client-side classifier that reads
  messages before they are sealed — the "chat control" model is out;
- no scanning on a server, because there is no server copy to scan;
- no hash matching of our own: hash databases run by organisations such as NCMEC, and services
  such as PhotoDNA, are licensed to recognised organisations, not to us, and we will not build or
  buy a copy;
- no automatic upload of a chat, a file or a key. By default we do not tell anyone who a reporter
  or an author is; we disclose a person's identity only where the law requires it, including a
  duty to report CSAM where such a duty exists, and the final list of exceptions is for the lawyer.

Where a lawful request from a competent authority exists, we answer it through the lawyer and to
the extent the law requires. We do not run our own investigation. We do not have the content, so
we cannot hand it over.

**What a report can and cannot achieve.** Delisting removes our recommendation; it does not remove
the community. Its members keep their copy, its owner can still invite people privately, and a
fork can list it. We say this because the opposite is often assumed: a removed listing is not a
deleted community, and it is not a finding that everyone in it did something wrong. The owner can
appeal (see [section 3](#3-a-central-complaint-base-threats-and-limits)).

Credible imminent harm or CSAM is handled first, on a best-effort same-day basis. We are not an
emergency service: in an emergency, contact the local authorities.

## 2. Unwanted content: subscribable lists

Spam, scams, adult content and graphic cruelty are not illegal in general, so a global decision
about them would be wrong. Instead, the design is **subscription lists**, in the spirit of
ad-blocker filter lists: a list is data, not code, and it is a choice, not a rule.

A list is a signed file with a name, a publisher key, a version, a date and entries. It is
published as data and can be checked without trusting whoever handed it over. Entries match
**public identifiers**: a community ID, an invitation link or its hash, a public name as a weak
hint. They cannot match message text, because the list never sees it and neither do we.

Lists are not in the build yet. What follows is what a list must do when it ships, not a
description of a setting that exists today.

### How a list works

- **On by default.** The build will ship with a default list enabled. A first-run notice will say
  so; the switch is in settings, not buried in a submenu.
- **All of them can be turned off.** Turning a list off stops it filtering, without a warning
  loop or a confirmation maze. A person who wants to see everything can.
- **The effect is local.** A list can hide a community from the catalog and from search, show a
  warning before joining, or refuse to open an invitation until the person confirms. It never
  deletes a message or a community, and it never changes what other people see.
- **Many lists, no single point.** Anyone can publish a list. The app accepts a list by its link
  or key; subscribing to several is normal. A list that is wrong, abandoned or captured can be
  dropped without losing the others.
- **Attribution.** A list names its maintainer and an appeal contact. Its signature makes the
  publisher answerable; it does not make the list correct.

### 18+ communities

Adult communities are not part of the first wedge and are outside the pilot. They are not a
blocklist entry: a gate that asks for a date of birth and believes the answer is not a check, and
we will not pretend it is. If they are ever listed, it will be after a lawyer has chosen an age
check that means something, and after the product has a place to store its result and a rule for
what is not stored. Until then an adult community can exist privately, like any other, but it is
not listed, recommended or advertised by us. A default list may warn about adult content; that
warning is not an age check.

## 3. A central complaint base: threats and limits

Even a narrow base is central: reports about communities we list collect in one place, and that
place will be attacked. The design assumes it.

### A report is a signed statement

A report is signed with the reporter's key. No real name is required and no account is created:
the key is the handle used for limits, for deduplication and for an appeal. An unsigned message
can be read as a signal, but it cannot on its own cause an action. We keep the report, the link
and our decision for as long as the lawyer decides the law allows; until that is settled we keep
the minimum needed to handle the report and say so in the transparency report. We do not keep the
material, and we ask reporters not to send it.

### Limits

Initial values, changeable by policy rather than by code:

| Limit | Value |
|---|---|
| Open reports per key | 5 |
| Reports per key per day | 20 |
| Open reports per (reporter, community, category) | 1 |
| Priority review | 10 or more distinct reporters in 24 hours |
| Automatic action from volume alone | none |

Volume triggers review, never an automatic delisting. Duplicates are folded; a campaign of new
keys is visible as a pattern, not as ten separate truths. "Distinct reporters" means distinct
keys, and keys cost nothing: ten fresh keys are ten keys, not ten people. There is no automatic
action from volume, and Sybil resistance rests on manual review by a person.

### Deadlines and who decides

| Step | Target |
|---|---|
| Acknowledge a report | 3 business days |
| Decide on a normal report | 10 business days |
| Decide on credible imminent harm or CSAM | same day, best effort |
| Decide an appeal | 10 business days |
| Relisting review | 10 business days |
| An undecided report expires | the retention period the lawyer sets; the minimum until then ([section 5](#5-open-questions)) |

A **complaints operator** owns the queue. A decision to delist for illegal content needs two
people: the operator and a second reviewer. During the pilot the operator is the project lead and
the second reviewer is another member of the team; after it, two trained operators. There is no
independent tribunal behind this, and we will not describe one. Every decision is recorded with its
date, category, surface and public reason.

### Appeal

The owner of a community may appeal a delisting once per decision, with a signature from the key
that controls the community. An appeal is decided by someone who did not make the first decision.
A clear error is reversed at once; otherwise the listing stays removed while the appeal is
decided. A successful appeal relists the community and is counted in the transparency report.
A second delisting for the same reason is possible, and is again appealable.

### What the owner of a community sees

- the surface affected (catalog, invitation page, recommended list, advertising);
- the category and a public reason, with the date;
- the appeal window and where to appeal;
- not the reporter's key, unless the reporter agrees or a lawful request requires it;
- not our internal notes.

If we know a contact for the listing, we write to it. If not, the change is visible where the
community used to be listed. A community in a fork or on a private invitation is outside our
reach, and then there is nothing to notify and nothing to appeal.

### What we do not promise

We do not promise to review every message, to verify content, to remove a community from the
network, to protect it from a fork's catalog, or to detect what we cannot see. We do not promise
24/7 staffing, anonymity from us (we see the report and the key), or resistance to a lawful order.
A delisted community is not declared illegal, and a listed one is not endorsed. A subscription
list is not a safety certificate and may be wrong or incomplete. Reporting does not create a
lawyer-client relationship and does not replace the police.

### Forks

This policy covers the official build signed with our release keys, our catalog, the invitation
pages we host, our collections of communities and invitations (bootstrap and recommended lists),
and our advertising. A fork that changes the code or publishes its own catalog has its own rules;
its authors answer for it. We cannot delist a community from a fork, revoke an invitation we did not
issue, or make a fork's client honour our lists. A fork may reuse our lists — they are signed and
checkable — but it is not obliged to. A fork that presents itself as official is a matter of
release keys and naming, not of moderation.

### Threats

| Threat | How it hurts | What limits it |
|---|---|---|
| False reports (poisoning) | Innocent communities are delisted to make the base useless | Signed reports, one open report per pair, review before action, appeal, expiry, reversibility, published counts |
| Takedown of a competitor | A campaign of fresh keys targets one community | Proof of control for an appeal, pattern detection, no automatic action, second reviewer, transparency |
| Pressure on us | Demands to delist broadly, to add categories, or to name reporters | Written narrow scope, legal review, published counts, a named operator; we do not promise to resist a lawful order |
| Flooding the queue | Real reports wait behind noise | Per-key limits, deduplication, priority by category, unsigned claims not actionable; the queue budget is an open question ([section 5](#5-open-questions)) |
| Exposure of a reporter | Retaliation against someone who reported | No real names, key only, key not shown to the owner, minimal retention, an explicit warning that we see the key |
| Overclaiming | People read "delisted" as "proven illegal" or "safe" | Wording that names the surface and the action, no "verified" badges, an explanation in the catalog |
| A captured list | A list hides legitimate communities or promotes spam | Lists are signed and attributed, several can be used, the effect is local, dropping one is easy |
| The base as a choke point | One queue becomes the place to pressure or capture | Plural lists, an optional catalog, local blocking, forks free to ignore us |

## 4. Admin tools: the product and our catalog

The two are often confused, so they are separated here. A tool inside a community works because
every member checks the group's signed log; a tool in our catalog works because we publish the
catalog.

### In the product (the group log and local settings)

- delete another person's message as a moderator, with an entry in the moderation log;
- time a member out, remove them, or ban them;
- revoke an invitation, or require approval for each newcomer and decline a request;
- roles and per-channel permissions, an announcements channel, slow mode;
- delete the group, by the owner, after typing its name and the app password;
- block a person locally, which is a personal choice rather than a community action.

Their limits are part of the design, not a bug: a member with a modified client can keep a copy of
what was deleted, because deletion is a request honoured by members' apps, not a server wipe.
Hidden channels are not possible yet, because all members hold the group's keys.

### In our catalog and on our pages

A public catalog may not be part of the pilot at all ([section 5](#5-open-questions)). Until it
exists, the pilot runs on the product tools above alone, and the actions below apply only where the
surface itself exists.

- delist a community, unpublish its invitation page, remove it from our recommended and bootstrap
  lists of communities and invitations, and stop promoting it;
- revoke an invitation link that we issued or distributed;
- keep a "not listed" mark so relisting goes through review.

We do not touch the community's members, messages, keys or history, and we cannot: we do not have
them. An owner who appeals proves control with a signature from the community's key; we do not
need their member list.

### Not built yet

Each of these needs its own task and a security review before it ships:

- a report button that sends a report — category, link, surface and the reporter's key, with an
  explicit confirmation and no automatic attachment of content;
- owner notification and an appeal screen;
- list subscription in settings: add a list, turn the default off, see what a list hides;
- an age check for 18+ communities, after the lawyer decides what it is.

## 5. Open questions

- **Lawyer.** Which law applies to the catalog operator; what duties follow for CSAM, for
  notice-and-takedown and for age-restricted content; what may be kept and for how long; how to
  answer a lawful request without holding content; which duty, if any, to report CSAM overrides
  our default of not disclosing a person. Until this is answered, the illegal layer is limited to
  our own surfaces and manual review, reports are kept for the minimum needed, and the retention
  period is stated in the transparency report.
- **Age verification.** Which method counts as a check, what it stores, who is the controller,
  and what a fork does without it. 18+ stays outside the pilot and outside the catalog until this
  is settled.
- **Who operates complaints.** A named role, its training, the second reviewer, cover for
  absence, and the path to the authorities. During the pilot this is the project lead; that is not
  a permanent answer.
- **Registry of lists.** Where lists are published and discovered, who may publish, how a list is
  signed and revoked, and whether we host lists or only link to them. A list must not become a
  place to distribute illegal identifiers.
- **SLA.** Business-days targets above are a proposal. Whether there is an urgent channel, who
  watches it, and how often a transparency report is published are decisions for the owner and the
  lawyer.
- **Queue budget.** How many open reports may be in review at once, and what happens when that
  number is reached: a longer wait, a triage order, or another operator. The limits above bound one
  reporter, not the queue.
- **Catalog in the pilot.** Whether a public catalog exists at all during the pilot, and if so,
  what a community must show to be listed. The pilot is 3–5 communities; a catalog may be later
  than the pilot.

Related: [Groups and spaces](../groups.md#moderation) — what a moderator can already do;
[FAQ](../faq.md#is-it-anonymous) — what EchoFog does and does not hide.
