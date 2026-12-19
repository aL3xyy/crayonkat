# Test files

Signed by the real `ssh-keygen` with a throwaway key that was deleted right after, so nobody can sign anything else with it. Only `test.pub` is kept.

```bash
ssh-keygen -t ed25519 -N "" -f test        # and once more as "stranger"
ssh-keygen -Y sign -f test -n crayonkat-release release.json           # release.json.sig
ssh-keygen -Y sign -f test -n git release.json                         # release.json.git.sig
ssh-keygen -Y sign -f stranger -n crayonkat-release release.json       # release.json.stranger.sig
```

Git keeps these files byte for byte (`-text` in `.gitattributes`). A changed line ending would break the signatures.

To change `release.json`, make a new throwaway key and sign all three again.
