# 014 — The helpers with admin rights

Status: Looked at on 2026-12-23, left as it is · Windows only

## The question

Changing the DNS, the traffic modes and Net Fusion need admin rights. CrayonKat runs without them, so it starts a second copy of itself and Windows asks for permission.

Windows starts whatever is at the path of `CrayonKat.exe` at that moment, and that file is in the user's own folder. A bad program in the same account could rename it and put its own file there. Then a Yes for CrayonKat would give admin rights to the wrong program.

## Why it stays

It takes a bad program that already runs in the person's account. That one doesn't need this way in. It can also:

- close CrayonKat, replace the file and wait for the next start. Then the app itself is the wrong one, and it decides what gets admin rights.
- ask for admin rights itself, with the name and the picture of CrayonKat. CrayonKat has no paid certificate, so Windows says "Unknown publisher" for both.
- start a helper with orders of its own. The helper doesn't check who started it, because everything it could check can be faked from the same account. Windows still asks first.
- read the person's files and use the websites they're logged in to, without any admin rights.

Every app that installs without admin rights and has no certificate is in the same place.

## What was considered

| | Stops a swap while CrayonKat runs | Stops a swap before the start | Stops a fake question | Cost |
|---|---|---|---|---|
| Lock our own file while it runs | Yes | No | No | Touches the one-click update. A mistake there could break updates for everyone |
| A protected copy of the helper in Program Files | Yes | No | No | Each update has to replace it with admin rights, and the uninstaller would leave it behind or ask |
| The whole program in Program Files | Yes | Yes | No | The setup and every update need a Yes from Windows |
| A paid certificate | No | No | It shows who made the program, so a fake can be told apart | Money every year |

The lock works: a small test program on Windows 11 held its own file open and allowed others only to read it. Renaming, replacing and changing it were refused, and it still started. But it only stops the first of many ways, so it isn't worth a risk for the updates.

**What would help most is a certificate.** That's a decision for after v1.

## What's already safe

- The network driver is written to Program Files and loaded from there. A changed one isn't used.
- CrayonKat loads DLLs only from the Windows folder, also with admin rights, so one placed next to `CrayonKat.exe` isn't used.
- The helper that changes the DNS starts `ipconfig` with its full path.
- CrayonKat only talks to the helper it started. The helper has to show a secret that's new each time.
- A helper can only do its one job: change or clear the DNS, run a traffic mode or run Net Fusion. The last two end when CrayonKat does.
- Updates are only installed when their signature is right.
