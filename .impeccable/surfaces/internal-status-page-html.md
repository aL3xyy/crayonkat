---
version: 1
slug: "internal-status-page-html"
primary_target: "internal/status/page.html"
related_targets: []
---

# Surface brief: CrayonKat status page, dashboard, add/edit form, first run

Mode: Operate. Audience and job: see PRODUCT.md. Screens: status page (read-only, any device), dashboard list, add/edit monitor form, first-run empty state, remote-device notice. Code-led, Go html/template + one CSS file + a tiny theme script; no framework.

User steer (verbatim): "heavy on the eyes so add a dark mode theme too with switch and the switch should have animation,when it switches to dark mode it should have a clean transitions."

## Direction contract

THESIS: A calm neutral monitor where colour only appears when a site needs you. Refuses the category default of green pills, green bars and stat cards everywhere.

OWN-WORLD: One neutral scale (light #fafafa to #0a0a0a, mirrored in dark), 1px hairline borders, 8px radius, flat surfaces, no shadows beyond a 1px lift on menus. The system UI font stack, no web fonts (page weight budget), tabular figures for every number. History bars are grey when fine; only amber (slow), red (down) and a darker grey (unknown) carry colour. The one accent is the cat's crayon.

STORY: Glance at the sentence ("Shop is down" / "All 7 monitors up"), scan the table for the coloured row, open it in place for reason, since when and latency, then (on the local machine) jump to the dashboard to add or edit a monitor.

FIRST VIEWPORT: Top bar: cat 28px + "CrayonKat", Status / Dashboard tabs, theme switch at the right (dashboard also has "Add monitor"). Below, a summary block: cat 64px whose pose and crayon colour show overall state, an h1 sentence, and "6 of 7 fine · updated 14:14:32". Then one bordered table: Monitor, Status, Last 60 checks, Uptime, Latency.

FORM: Quiet grey (challenger, card 2 of the hand, catalog digital-design-canon-monochrome-product-marketing), seed:384561bdf5dfb709. Signature move: the pixel cat as the overall-status indicator (drawing / alarmed / asleep / inviting), with its crayon in the state colour; plus the theme switch's circular reveal.

FINISH: "unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance"

## Constraints
- Status works without JS; theme defaults to the system and the switch stores the choice in localStorage.
- prefers-reduced-motion: no cat animation, instant theme swap.
- Status never by colour alone (word + colour). Targets hidden on the status page.
- Page weight budget: HTML+CSS+JS+font under ~60 KB gzipped.
