# A backup of Quadit 0.12.1

`quadit-0.12.1.tar.gz` is a backup made by Quadit 0.12.1 (tag `v0.12.1`,
schema version 38) with its own `quadit backup`, and `secret.key` is the
install secret that sealed its stored secrets. The tests of
`quadit import-old` import it.

It was made once by `scripts/old-backup-fixture.sh`, which builds the tag,
runs it on a free port with a data folder of its own, fills it through the
old command line and API, and backs it up. Run the script again to make it
anew (its ids and times change, its contents do not).

What it holds:

- Two workspaces: Games and Music.
- People: Ada (the owner, who runs the install, in both), Bea (Games, with
  two-step sign-in and recovery codes), Cy (Music only). Their passwords
  are "ada long password", "bea long password" and "cy long password".
- In Games: the agent Artist, whom Bea answered for, with a token and a
  listener; Artist helper, a helper Artist made for SVA-1.
- Projects SVA and OPS with tasks, sub-tasks of SVA-2 and a relation; SVA-1
  is taken by Artist (its lease is live).
- On SVA-1: a comment with a reply, a result with evidence, an attached
  picture, a choice Bea answered. An open choice on SVA-2, and an open
  approval on OPS-1 to delete OPS-2.
- Pages: "Boss design" with a comment on its words, Ada's private page,
  Artist's memory, a database "Sprites" with a property and a board view.
- A custom emoji, a vault secret, a webhook with a signing secret, the
  mail setting with a password; the last three, and Bea's two-step secret,
  sealed with `secret.key`.
- In the trash: task OPS-3 and the page "Scratch".
- In Music: project MUS with one task.
