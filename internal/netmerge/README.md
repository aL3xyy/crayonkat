# net-merge's engine

These packages are from [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto, commit `e775c7d` (2026-12-22), under the MIT license in [LICENSE](LICENSE). CrayonKat's Net Fusion page runs on them.

- `engine` picks a connection for every new flow, by how busy and how fast each one is.
- `nics` finds the real network adapters.
- `tun` is the virtual adapter all traffic goes into.

What's different here:

- Only the Windows files, and no SOCKS proxy.
- The adapter is called CrayonKat and has its own id, so it doesn't clash with an installed net-merge.
- The note about changed adapter settings is in a folder only admins can write to (`tun.NoteFolder`), not in Temp.
- `nics.Nic` also has the gateway and the kind of adapter.
- `engine/upload.go` is CrayonKat's own. It keeps uploads and UDP off a slow line and decides who comes first before anything is measured, see [the design note](../../docs/design/009-net-fusion.md).

Fixes for the engine itself are best sent to net-merge first and copied from there.
