# Change log

## Version 26.12.25 - Released December 26, 2026

### Fixed

- **Map covering an open tile**
  - Opening a tile, such as Transcripts, now covers the whole board. A new map pin and its follow popup stay behind the open tile.

- **Recent alerts rail**
  - The Recent alerts rail is removed. Alerts stay on the Alerts tile, and alert sounds still play.

## Version 26.12.24 - Released December 26, 2026

### Added

- **Tile board**
  - The scanner page is a board of tiles instead of tabs. Settings is a button in the top bar, next to Sign out.
  - Click a tile to open it, and click out to go back to the board. Incidents, Map, Alerts, Transcripts, and Stats can be added, removed, moved, and resized. The layout is saved in the browser.

- **Public API (#401, #402)**
  - Tools can read tone sets, unit labels, one call, and call audio, and can filter transcripts by radio ID. Audio downloads use the same access rules as transcripts and have their own rate limit.

### Fixed

- **Search archive play (#403)**
  - Pressing play on a search result while the live feed is on now plays that call. Before, the first press turned the feed off and nothing played. Playback can move through the result list, then the live feed comes back.

- **Import Units (#405)**
  - After a unit list is imported, the admin stays on Import Units. A second list can be imported without the system menu taking over. Import Talkgroups stays on that tool the same way.

- **Talkgroup checks in search (#408)**
  - Checkmarks follow the talkgroups that are selected, including after the picker is closed and opened again.

- **Continue free (#399, #400)**
  - Switching to the free plan asks before a paid plan that still bills is canceled. If the last payment failed, the page offers Update payment method.

- **Stripe webhooks (#397, #398)**
  - A renewal invoice on a newer Stripe API version is matched to its subscription, so a failed renewal still gets the grace period.
  - A paid invoice no longer marks a canceled subscription active.
  - Another subscription on the same customer no longer overwrites the one the listener is on.

- **Database driver (#406)**
  - The PostgreSQL driver is updated to pgx v5.8.0.

## Version 26.12.23 - Released December 22, 2026

### Fixed

- **Old calls not being deleted**
  - On a busy server, cleanup of calls past the retention setting could run for days without finishing, so old audio stayed in the database. Each deleted call searched the whole patch and keyword match tables. Both now have an index, built in the background after the update without stopping new calls.
  - Expired calls are deleted 500 at a time, and each batch is saved as it goes. A restart no longer throws away the progress. Before, the whole cleanup was one delete that started over.
  - The log shows how many expired calls were deleted.
  - The first cleanup after updating may have a large backlog. The database files do not shrink, but new calls reuse the space.

- **Log cleanup**
  - Old logs are deleted in batches, and the server can keep writing logs while it runs.

## Version 26.12.22 - Released December 22, 2026

### Fixed

- **Emailed mobile setup link**
  - The link opens a page with steps instead of trying to launch the app by itself, which could leave people on a page that did nothing. On a phone it has an install button, **Open the app**, and **Copy link**. On a computer it says to open the link on a phone.
  - A link that was already used or replaced says so, and explains how to add the scanner with an email and password.
  - Links that were already emailed and not used yet open the new page too. Viewing the page does not use up the link.

### Improved

- **Mobile setup email**
  - The email says to open it on a phone and includes the App Store and Google Play links.

## Version 26.12.21 - Released December 20, 2026

### Fixed

- **Core kept a short piece instead of the full dispatch**
  - When one receiver breaks a long transmission into pieces while the other receivers are still recording it, the pieces stay with that transmission instead of being split off as new key-ups. Before, a 1.4-second tail could be uploaded first and the full-length copies from the other receivers were discarded, so the dispatch audio and transcript were lost (and tones waiting for that voice attached to the next call).
  - A key-up that is split off is no longer merged straight back in. The two steps disagreed about when the earlier call ended and looped thousands of times a second until the open copies finished.

## Version 26.12.20 - Released December 17, 2026

### Fixed

- **Listener directory**
  - Scanners full-sync listener emails (with name and account status) to the relay on startup and periodically, so mobile lookup by email finds the right server.

## Version 26.12.19 - Released December 17, 2026

### Fixed

- **Core multi-site copy selection**
  - A site that finished early no longer cancels other freqs still holding the same talkgroup after 10 seconds. Sites that are a second or two apart, or one path that drops while others keep recording (including a late “copy”), stay open until they finish, cancel, restart on the same frequency, or hit the two-minute hang limit.
  - The next key-up can still split off while a same-transmission holder is open, so a stuck mid-call copy does not glue the following unit for two minutes.

- **Priority play resume (#391, #392)**
  - P1 / P2 / P3 cut a lower-priority call that is already playing. The interrupted call goes back on the queue and plays after the higher-priority one.
  - Interrupted calls show in Recent when they are cut off, so they are not missing from the activity list.

- **Archive search (#395)**
  - While Search archive is open without a calendar day filter, the first page soft-refreshes about every 20 seconds and prepends new calls so the list stays current.
  - Filters are saved when leaving the panel and restored when it opens again, then the search runs so you do not need to click again after switching tabs.

## Version 26.12.18 - Released December 16, 2026

### Improved

- **ThinLine 911 scanner links**
  - Sending a scanner to an agency waits for ThinLine 911 staff to approve it.
  - The send includes this scanner's name, support email, and public address, so ThinLine can reach the server owner.
  - A waiting send shows **Waiting** until staff approve or deny it.

- **Tone set locations**
  - The place field is **City, town, township, or village**.
  - Type to search the place list. ThinLine 911 supplies the names, including towns, townships, villages, and other places.

### Fixed

- **Scanner link rows**
  - The agency chips stay inside the row, so the line under each scanner link lines up with the other columns.

## Version 26.12.17 - Released December 16, 2026

### Improved

- **ThinLine 911 tone set locations**
  - Systems start collapsed. Open a system to see its tone sets.
  - Click a tone set, or its place, to set the location right under that row.
  - **Location for all** opens under that talkgroup. A bulk location still opens above the list.

### Fixed

- **Restart during call cleanup**
  - A restart no longer waits for old-call cleanup to finish. Startup checks whether each column, table, and index is already there and skips the change when it is, so cleanup can keep running and new calls keep being saved.

## Version 26.12.16 - Released December 16, 2026

### Added

- **ThinLine 911 admin page**
  - Admin has a **ThinLine 911** section for this server's connection, tone alerts, and scanner links.
  - The ThinLine 911 address is fixed. Alerts, tone-set sync, and scanner links try the backup servers when the main address can't be reached.
  - A server with no key can **Request a key**. Staff approve it in ThinLine 911, and this server saves the key itself.
  - Tone alerts lists every tone set. Each forwarded tone set gets a state, county, and optional city, then **Sync to ThinLine 911**.
  - Scanner links are the listen links that only work in the ThinLine 911 app. A new link can be sent to an agency. A new app key, or deleting the link, is sent to the agencies that have it.

### Improved

- **Tone forwarding moved off the channel page**
  - Sending tones to ThinLine 911 is set on the ThinLine 911 page instead of each channel. The channel page says where it moved.
  - On first start, existing ThinLine 911 forwarding is copied onto that connection, so alerts already set up keep going out.
  - A tone set is synced only after it has a ThinLine 911 location.
  - Public share links stay on **Share Links**. App-only links are on the ThinLine 911 page.

## Version 26.12.15 - Released December 15, 2026

### Added

- **Incident grouping** ([#385](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/385))
  - Optional grouping of a dispatch call and the radio traffic that follows it into one incident with a feed card. Off by default (`incidentGroupingEnabled`).

- **Facebook social posting for incidents** ([#386](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/386))
  - Connect Facebook pages in admin, post an incident graphic, caption, and scanner link. Page tokens stay server-side. Maps use OpenStreetMap tiles.

- **Transcribe on tone only** ([#387](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/387))
  - Per-talkgroup toggle: after local tone detection, STT runs only when a tone set matched, so busy channels do not burn transcription on routine traffic.

- **Multi-level Priority Play** ([#380](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/380))
  - Web bolt cycles Off → Standard → P1 → P2 → P3. Higher levels play ahead in the queue without interrupting the call already playing. Phone app matches via Shorebird patch on 26.11.041.

- **Alerts & Text channel filter** ([#379](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/379))
  - Filter transcripts to All, Live feed on, Favorites, or Scan lists.

- **Control site on Recent and now-playing** ([#368](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/368))
  - Shows the call’s site label or site ID when the ingest path provides it.

### Fixed

- **Past-due listeners sent to a dead checkout** ([#373](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/373), [#374](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/374))

- **User Groups list order was random** ([#375](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/375), [#376](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/376))
  - Groups are sorted A–Z.

- **Stripe customer missing at checkout for automatic tax** ([#383](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/383), [#384](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/384))

- **Call duration missing in Search and Recent** ([#377](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/377), [#372](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/372), [#389](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/389))
  - Duration is probed and stored before write, included on live call JSON, and shown in Recent (e.g. `14s`).

- **Mobile web hub had no Sign in / Create account with a free group** ([#388](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/388), [#389](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/389))

- **Alert cooldown on double-tone agencies** ([#378](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/378))
  - A pre-alert blocks a *different* call’s full push inside the cooldown window; the same call can still upgrade pre → full. Cooldown uses the tone talkgroup consistently.

- **Changing a user’s group in admin did not update the list** ([#382](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/382))
  - Primary group and memberships stay in sync; the list label resolves from the current primary id.

### Improved

- **Auto-populated talkgroups stay off the live feed** ([#381](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/381))
  - New channels start inactive in Channel Select; group ACL wildcards are unchanged.

## Version 26.12.08 - Released December 15, 2026

### Security

- **Listeners no longer receive server secrets**
  - The configuration sent to every listener (including anyone on a share link) included the email service API key, domain, and template ID. They are no longer sent. **Change the email service API key after updating**, since any listener could have read the old one.
  - Talkgroups sent to listeners included the tone forwarding URL and API key. They are no longer sent; tone forwarding itself is unchanged.

### Added

- **Share links that only work in the ThinLine 911 app**
  - New **Only in the ThinLine 911 app** switch on each share link. When it's on, the link gets its own app key (shown on the link with **Copy** and **New key**).
  - ThinLine 911 uses the key to give its app a short-lived signed pass. Without a valid pass the link acts as if it doesn't exist, so a copied link does nothing in a browser or another app.
  - Passes can't be valid for more than 24 hours. **New key** cuts off the old one right away.

### Fixed

- **Share links now always show only what the link allows**
  - Opening a share link in a browser that was already signed in used that account's access instead, so Alerts, Transcripts, Stats and Map showed up. A share link tab now ignores the saved sign-in and looks exactly like it does for a visitor.
  - Signing in from a share link tab (for example with **Sign up to unlock**) leaves the link and uses the account's own access.

- **Thinline Radio Core no longer holds a talkgroup on a stuck open recording**
  - When one site already has a ready copy, another site's recording that stays open more than 10 seconds is released so Core can ask for the ready copy. A site that starts a new recording on the same frequency also releases its own still-open one there.
  - Tone orphan alerts wait up to 45 seconds more while Core is still collecting voice for that talkgroup, so stacked tones are less likely to fire “no voice” while a late site copy is still open.

### Improved

- **Faster startup on servers with a lot of calls**
  - A startup check counted every stored call before the server would answer, which took about a minute on large servers. It now stops at the first call it finds, so it's instant.

- **Tone forwarding to ThinLine 911**
  - Renamed from TonesToActive to ThinLine 911. Turning it on fills in the ThinLine 911 address.
  - Retries for about a minute, and falls back to the direct server addresses when Cloudflare is down.

## Version 26.12.07 - Released December 1, 2026

### Improved

- **Admin console on phones**
  - The section sidebar is now a slide-out menu on phones and small tablets. A sticky bar under the header shows the current section; tap it to open the full labeled menu (including the Systems list). Picking a section closes the menu and returns to the top of the page.
  - User Groups, API Keys, and Systems lists show one card per row on phones, with each row's actions in a button strip, so nothing runs off the side of the screen.
  - Users rows stack on phones: name, email, edit, and the actions menu on top; group, status, and last login underneath. In the edit panel, email and PIN get their own full-width lines.
  - Talkgroup rows stack on phones (ID, label, edit, delete on top; name, group, tag, alerts toggle below), and the Add / Sort buttons wrap instead of widening the page.
  - Logs show level, category, and time on one line with the full message beneath.
  - Groups & Tags give the label field the room on phones (drag and ID columns are hidden; tag color shrinks to its swatch).
  - Admin dialogs use the full phone width, with tighter padding and action buttons that wrap.
  - Tools shows its labels on phones instead of icon-only chips.
  - The system detail header (Save / Delete) wraps cleanly on narrow screens.
  - Todos no longer clip messages that wrap to a second line.
  - Drag-to-reorder is hidden on phones; reordering is still available on desktop.

## Version 26.12.06 - Released November 30, 2026

Subscription improvements contributed by [@msullivan1993](https://github.com/msullivan1993) ([#367](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/367), [#370](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/370)).

### Added

- **Subscription bundles on the Sign Up page** ([#366](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/366))
  - New listeners can now pick a subscription bundle (All Access or individual member tiers, Monthly or Annual, with a running price) directly during sign-up instead of signing up on a free tier and changing plans afterward.
- **Monthly ↔ Annual billing switch for bundle subscribers** ([#369](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/369))
  - Added `POST /api/subscription/interval` and account-page controls so live subscribers can switch between monthly and annual billing in place with a review preview, proration credit, and billing cycle restart.

## Version 26.12.05 - Released November 29, 2026

### Fixed

- **Log in and Sign up for free group listeners** ([#365](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/365))
  - Visitors listening on a free group now get a top bar with **Log in** and **Sign up** buttons, so existing subscribers on a new device or browser can sign in.
  - **Log in** opens the sign-in screen on the Sign In tab. **Sign up** and **Upgrade** open the Sign up tab, which now has an "Already have an account? Sign in" link.
  - Locked tabs show an "Already have an account? Log in" link under "Sign up to unlock".

- **Remove the last paid plan from the phone browser account page** ([#364](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/364))
  - The phone browser account page now shows **Remove** on the last paid plan when a fallback tier is configured, using the same rule as the desktop settings page.
  - Removing the last paid plan first warns that it cancels the subscription, with the date access ends and the tier the account moves to.

## Version 26.12.04 - Released November 29, 2026

Subscription billing improvements contributed by [@msullivan1993](https://github.com/msullivan1993) ([#353](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/353), [#355](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/355), [#357](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/357), [#359](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/359)).

### Added

- **Review plan changes before applying** ([#354](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/354))
  - Live subscription changes now show a review step first with what changes, the amount charged or credited now, and the next renewal amount and date.
  - When a bundle change adds coverage, listeners can replace their existing regular paid plans in the same Stripe update.
- **Option to restart the billing cycle on plan changes** ([#358](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/358))
  - Outside of trials, the review step lets listeners choose between **Keep my renewal date** (prorated) and **Start my new plan today** (resets the billing cycle, credits unused time, and bills a full new period now).
- **Optional referral email field at checkout** ([#361](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/361))
  - New **Options → Stripe → Collect Referral Email** toggle (off by default) adds an optional "Referred by (email)" custom text field to Stripe Checkout so operators can track referrals in Stripe.

### Changed

- **Mid-cycle plan changes are billed immediately, all or nothing** ([#352](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/352))
  - Upgrades on a live subscription are charged right away instead of waiting for the next renewal. If the card is declined or requires authentication, the change is not applied and HTTP 402 is returned with a clear message.
  - Failed plan-change invoices no longer mark the user `past_due` or alter PIN expiry.

### Fixed

- **Automatic tax on bundle changes** ([#356](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/356))
  - Adding an automatic-tax bundle to a subscription that didn't have automatic tax now enables Stripe Tax on the subscription and clears fixed tax rates in the same update, falling back to existing tax settings if the customer has no usable address.

## Version 26.12.03 - Released November 29, 2026

Contributed by [@msullivan1993](https://github.com/msullivan1993) ([#342](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/342), [#344](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/344), [#346](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/346), [#348](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/348), [#350](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/350)).

### Added

- **"Replaced by paid tiers" fallback groups** ([#343](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/343))
  - A free user group can now be marked **Replaced by paid tiers**. Users leave it while they hold any paid tier and are put back in it when their last paid tier ends, after checkout, subscription changes, bundle changes and cancellations.
  - While a paid tier is held, fallback groups are hidden from the add-plan list and can't be re-added.
- **Optional promotion codes at checkout** ([#349](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/349))
  - A new option lets users enter Stripe promotion codes on the checkout page. It's off by default. Bundle checkouts now list the bundle first.

### Changed

- **Removing the last paid tier cancels at the end of the billing period** ([#345](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/345))
  - Users are warned first and keep access until the period ends. Trials still end right away. The last paid tier can also be removed when a fallback group will take its place, and tiers left on an ended subscription can be removed.
  - When a canceled user goes back to a fallback group, their PIN expiry is cleared.
- **Account page shows each bundle as one plan** ([#347](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/347))
  - A bundle is one row with a single Remove button. The page reloads after plan changes so access and PIN state are current, but not when only the counties inside a bundle change.
- **Mobile app support for bundles and subscription status** ([#351](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/351))
  - The account details sent to the mobile app now include the subscription end date, trial and pending-cancel state, the fallback tier, and which bundle each membership belongs to, so the app can pick and change bundle plans.

### Fixed

- **Live groups no longer pick up a delayed group's delay** ([#341](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/341))
  - When a user is in a live group and a delayed group that cover the same system, calls the live group allows are no longer delayed.

## Version 26.12.02 - Released November 28, 2026

### Changed

- **Admin Assistant uses the newest OpenAI models**
  - When the Admin Assistant model is left blank, it now picks the best model your API key can use, starting with GPT-6.2 Sol and falling back through GPT-6.1 Sol, GPT-6 Sol, GPT-5.6 Sol, GPT-5.5 and older models. It no longer runs on the small naming model. If a model isn't available on your key, it moves to the next one automatically.
  - On OpenAI's own API, the assistant now talks to OpenAI through the newer Responses API. GPT-5.6 and later only allow tool use there. Other OpenAI-compatible endpoints keep working as before.
  - Set a model name under Options only to force a specific one, such as GPT-6.2 Astra for the hardest work (about four times the cost of Sol).

### Fixed

- **Admin Assistant recovers from failed steps instead of repeating them**
  - It no longer re-runs a step that already failed, or fires several copies of the same step at once. When it keeps hitting the same error, it changes approach, and if it's truly stuck it stops and explains what it tried, the exact error and what to try next.
  - Database errors now come back with the table's real columns and a plain hint about the cause. That includes the common mix-up between stored epoch times and dates.
  - It now knows how call times are stored, so questions like "what's the oldest audio we have" or "which talkgroups went quiet in the last 30 to 60 days" are answered from the actual call time instead of the date a column was added. Large-table lookups use fast queries instead of scanning every call.
  - Newer reasoning models no longer get a temperature setting they reject.

## Version 26.12.01 - Released November 28, 2026

### Added

- **Audio storage outside the database** (requested in [#235](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/235))
  - New **Options → Storage** panel chooses where new call audio is kept: the database (still the default), a folder on the server, or S3-compatible storage (AWS, Cloudflare R2, Backblaze B2, MinIO and similar, with a path-style option for MinIO).
  - Each call records where its audio lives, so changing the setting never breaks older calls. If a folder or S3 write fails, that call's audio is kept in the database and a warning is logged.
  - Every place that reads audio uses the stored location: playback, the audio download link, transcription, downstreams, tone history, the delay moderation preview and transcript review. Recently played S3 audio is cached in memory (64 MB by default).
  - Deleting calls removes their files, including retention pruning, purge all, deleting by ID and removing a talkgroup. A daily cleanup also removes files no call points to. It only touches files named the way the server writes them, and only once they're an hour old.
  - **Move audio** moves existing calls into the saved location in the background, with a progress bar, and can be stopped. **Test** writes, reads back and deletes a test file with the unsaved settings. The panel also shows call counts per location, the calls table size and free disk space.
  - Moving audio out of the database frees space PostgreSQL can reuse, but the database files only shrink on disk after `VACUUM FULL` or `pg_repack`. Audio kept in a folder or S3 is not part of database backups, so back it up separately.
- **Subscription bundles** (requested in [#332](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/332))
  - New **Admin → Subscription Bundles** page groups tiers, such as counties, into one bundle billed by quantity on a graduated Stripe price (for example 5 counties for $5/month, then $1 for each extra). Each bundle has monthly and annual prices, member groups, an optional cap, an optional All Access group, tax settings and trial days. **Check Stripe prices** checks the prices are set up correctly, and saves that conflict are refused with the reason.
  - The listener tier picker on the web scanner and mobile web shows the running bundle total and the cap. At the cap it offers All Access. Adding or removing counties, or switching to and from All Access, is one prorated change on the same Stripe subscription.
  - Pricing options can be hidden. Hidden prices still grant access to existing subscribers but are left out of the picker and the plan list apps receive.
  - The mobile app works with bundles without an update. Its county prices read as the bundle price, "Included in County Bundle" or the extra per-county price, and refusals such as reaching the cap show the server's message.
  - A mismatch between Stripe and a listener's access is logged and listed under **Billing mismatches** on the Subscription Bundles page, and never removes access.
- **Admin assistant rebuilt to carry out admin requests**
  - The assistant can now use any of the server's admin API routes, look up how each one works, and read and change the database. After a database change, the affected settings and talkgroups refresh in the running server without a restart.
  - It keeps the whole conversation, including what it has looked up, and the chat stays open when switching admin pages. It can work through up to 40 steps per message, running lookups at the same time, and sums up what's left if it runs out.
  - Every change is held for approval on a card showing exactly what will run, either the API request or the full SQL. Approving runs exactly that, once. A new **Auto-approve** switch applies routine changes without asking. Deletes, purges, password and API key changes, SQL without a `WHERE`, table structure changes and server commands always ask.
  - Passwords and API keys are still hidden from the AI model. A change that would send a hidden value back is refused, so a real secret can't be overwritten. SQL that reaches outside the database, such as reading server files or changing database roles, is refused.
  - **Options → Integrations → OpenAI → Admin Assistant model** sets the model the assistant uses. Leave it blank to use the chat model. Larger models handle multi-step requests much better than mini models.
  - Running commands on the server is off by default. To allow it, add `assistant_shell = true` to `thinline-radio.ini` and restart. Every command needs approval.
- **Priority Play** (requested in [#335](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/335))
  - The bolt icon on a talkgroup in **Channels** adds it to the listener's Priority Play list. When calls are queued, calls from those talkgroups play ahead of the rest, in the order they arrived, without cutting off the call that's playing.
  - With an empty list, calls play in the order received, as before.
- **Channels by group on the web scanner**
  - Each system in **Channels** has a **By tag / By group** switch, matching the mobile app. By group lists talkgroups under their radio groups, with an on/off switch for each group. A talkgroup in several groups appears under each, and talkgroups with no group are listed under **Ungrouped**. The browser remembers the choice.
- **Tone sets that alert on transcript keywords** (requested in [#334](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/334))
  - Each tone set has optional **Transcript keywords**. A tone set with keywords waits for the transcript and only alerts when one of them is heard. **Alert if no keyword matches** sends the alert anyway when none is heard.
  - A tone set with keywords and no tones works on an alerting talkgroup, so one shared paging talkgroup can be split into separate Fire, EMS or unit alerts.
- **Tone set improvements** (requested in [#333](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/333))
  - Tone patterns heard fewer than 3 times are listed in auto-learn with their audio and transcripts, and can be added right away instead of waiting for a third call.
  - Each tone set card has a history button that shows its most recent matched calls, with times, transcripts and audio.
  - Auto-learned tone sets are named after the talkgroup and tones, for example `73FDPAGE 594-422` or `73FDPAGE 594Hz`, instead of `Learned AB`.
- **Turn off duplicate detection for one talkgroup** (requested in [#336](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/336))
  - The talkgroup settings now have **Disable duplicate detection**, so calls on that talkgroup are never dropped as duplicates.
- **Page size on Tags and Groups** (requested in [#339](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/339))
  - **Admin → Tags** and **Admin → Groups** can show 20, 50, 100 or 200 rows per page, or all of them.
- **System and talkgroup lists in the public API** (requested in [#331](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/331))
  - `GET /api/public/v1/systems` lists the systems the key can access, with ID, ref, label, type and talkgroup count.
  - `GET /api/public/v1/talkgroups` lists talkgroups with their ID, ref, label, name, tag, groups and system. Filter with `?systemId=` or `?systemRef=`. Both use the `transcripts` scope and the key owner's access.

---

## Version 26.11.27 - Released November 27, 2026

### Added

- **Incident map: new pin flash, tone, follow and fullscreen** (from Bones's [#316](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/316))
  - Newly plotted pins flash and play a short tone once per batch. Set the flash length (0 turns it off), the tone and its sound under **Options → Mapping**. Servers that never set these get a 5-second flash and the Quiet tone.
  - Listeners can turn on **Follow new plots** to jump to each new pin; the choice is remembered in that browser.
  - The map can open fullscreen; the Map tab shows a placeholder while it is open.
- **Mapbox basemaps** (from Bones's [#316](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/316))
  - **Options → Mapping → Basemap provider** can switch the light, dark and satellite maps to Mapbox. The access token stays on the server: tiles are fetched and cached by the server's tile proxy, and the token is never sent to listeners.
  - Cached map tiles are now kept separately for each provider. Tiles cached by earlier versions are deleted once at startup and fetched again as listeners view the map.
- **Incident mapping diagnostics** (from Bones's [#315](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/315))
  - Each call now records why it was not plotted (for example no address found, no location in the transcript, unknown nature suppressed, or waiting for a tone match).
  - **Options → Mapping** lists recent calls that failed or were skipped, with counts by reason, filters, and re-geocoding of selected calls (up to 100 at a time, processed one after another).
  - Mapping data shows 24-hour quality per system and talkgroup: transcribed, mapped, failed, skipped and not processed.
  - System and talkgroup settings warn when their mapping location is incomplete.
  - When the map has no pins, the listener sees why (mapping turned off, or how many calls in the range failed, were skipped or weren't processed), counting only channels that listener can access.
  - Map pins show how many related calls they cover.
- **Listener visits** (from Bones's [#312](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/312))
  - Off by default. Turn on **Options → User Registration → Record listener visits** to start recording; tell your listeners if you do.
  - When on, opening the scanner records the visit's IP address, browser, origin, referrer, language, app or web, and share link name. Repeat loads from the same browser count as one visit.
  - Signing in from that browser within 20 minutes attaches the visit to the account. Failed sign-ins (wrong password, unknown email, suspended, unverified, bad PIN) are recorded without claiming someone else's visit. For an unknown email, the typed address is kept only if it looks like an email address.
  - **Admin → Users** shows each account's last address and visit history. **Admin → Listeners** adds recent visits that were never tied to an account.
  - Visits older than 30 days are removed, including at startup after recording is turned off.
- **Mark an SDR Health channel as not a control channel** (requested in [#322](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/322))
  - SDRTrunk remembers a DMR, P25 or NXDN channel as trunked once it has seen a control channel on it, even briefly, for example from a strong nearby system on the same frequency. A conventional channel can then raise control channel loss alerts indefinitely, and re-adding it in SDRTrunk does not clear it.
  - **SDR Health → Channels** now has **Not a control channel** next to each trunked channel. Marked channels raise no control channel loss alerts and do not count as lost; **Undo** turns the alerts back on.
- **Unit IDs in the public API and alert webhooks** (requested in [#331](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/331))
  - Transcripts from `/api/public/v1/transcripts` now include `units`, the unit IDs heard on each call. Single transcripts also include the system and talkgroup refs and labels, matching the list.
  - Alert webhook metadata includes the same `units` list.
- **Choose which system admins get server health push notifications** (requested in [#326](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/326))
  - **Admin → Users** now has a **Server Health Alerts → Push notifications** checkbox for each system admin. Turning it off stops that admin's push notifications for feeders going quiet, lost control channels, SDRTrunk errors, transcription failures and low disk space. It's on by default, so nothing changes until you turn it off.
  - The alerts still appear in **System Health** and still go to the server alert destinations. Manual system alerts still reach everyone.
- **Weather outside the US** (requested in [#317](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/317))
  - The dashboard weather card now takes a city as well as a US ZIP code, for example `London, UK` or `Sydney, Australia`. Places outside the US use Open-Meteo, a free worldwide forecast with no key needed, and show °C.
  - US ZIP codes still use the National Weather Service, and fall back to Open-Meteo if it's down. Severe weather alerts remain US-only.
- **Admin console in mobile browsers** (requested in [#321](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/321))
  - Phones and tablets were sent away from `/admin`. The admin console now opens in mobile browsers, and system admins get an **Admin** button on the mobile account page that signs them straight in.
  - On phones the section menu is a single row you can swipe, with labels, wide tables scroll sideways instead of being cut off, transcript parser rows stack, and dialogs fit the screen.
- **Keep incident pins inside chosen counties** (requested in [#324](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/324))
  - **Systems → Incident Mapping** has a new **Keep pins inside these counties** list. When counties are chosen, a geocoded pin that lands outside all of them is dropped instead of plotted, so a street name shared with a neighboring county or state no longer puts a pin there. The mapping log records these as `outside_county`.
  - It uses the county boundaries from **Options → Mapping → Import boundaries**. If none are imported for the chosen counties, pins are not filtered.
- **Several tone patterns for one tone set** (requested in [#329](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/329))
  - Each tone set now has **Additional patterns**: more tone pairs (A/B) or long tones that also trigger it, such as a department's all-call tone, a second tone pair or a siren tone. Previously each needed its own tone set and listeners had to subscribe to each one.
  - Listeners still subscribe to the one tone set and get a single alert whichever pattern is heard, even when several are heard on the same call. Auto-learn also treats additional patterns as already configured.
- **Alerts from beep and hi-lo alert tones** (requested in [#330](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/330))
  - Many departments dispatched without two-tone paging use an alert tone instead: a few short beeps, or a hi-lo tone that switches between two frequencies. Tone detection only recognized steady tones of 0.4 seconds or more, so these were never detected, however the two-tone fields were set.
  - A tone set pattern can now be an **Alert tone**: **Beeps** (one frequency, with a minimum number of beeps, so a single beep works) or **Hi-lo** (two frequencies, with a minimum number of switches). These are matched separately from two-tone paging, ignore speech, and alert subscribers like any other tone set. The tone is cut from the audio before transcription.
- **Alerting talkgroups can alert on keywords only**
  - New **Alert on every call** switch under **Alerting TG** in a talkgroup's settings. It is on by default, so existing alerting talkgroups keep alerting on every voiced call.
  - Turned off, the talkgroup still transcribes every voiced call, including calls shorter than the minimum call duration, but sends no alert of its own. Users' keyword alerts and tone alerts work on it as on any other talkgroup.
  - Turned off, every voiced call is transcribed even when no user has alerts set for the talkgroup.

### Fixed

- **Server crash when saving or deleting API keys** (reported in [#327](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/327))
  - Admin saves could stop the server with a fatal error when a config update was sent to open admin pages while one was connecting or disconnecting. Config updates now go through the single loop that manages admin connections.
  - An admin page that dropped mid-update could freeze config updates to every admin page until restart.
  - Changing transcription settings in quick succession could crash the transcription queue.
- **Saving a large system could delete most of its talkgroups** (reported in [#318](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/318))
  - Saving a system twice while its talkgroups were still loading sent only the talkgroups loaded so far, and the rest were deleted with their calls. The admin page now sends the stored list until loading finishes.
  - A save that removes talkgroups now lists them and asks for confirmation before anything is deleted.
- **Parser corrections and keyword lists looked unsaved** (reported in [#318](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/318))
  - Changes were saved but the page showed the list from when the admin page was opened. Both panels now load the saved list each time they open.
- **Removing a talkgroup stalled ingest and listening** (reported in [#328](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/328))
  - Removing a talkgroup deleted all of its calls in one step, holding up uploads and listeners until it finished. Talkgroups with calls now stay until their calls are deleted in small batches in the background, then disappear. The admin log shows progress. If the server restarts first, the talkgroup stays and can be removed again.
  - The same applies when talkgroups are removed some other way, such as a config import, Radio Reference updates or the admin assistant. A talkgroup that is removed and re-added with the same talkgroup ID in one save, for example by an import, keeps its stored calls instead of starting over.
- **Copy link did nothing** (reported in [#323](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/323))
  - Copy buttons in the admin pages and the Public API dialog failed silently when the server was opened over plain HTTP, such as a LAN address, and Safari refused the copy after **Create and copy link**. They now fall back to a method that works there. If a browser still refuses, the link is shown with a **Copy** button.
- **Tag colors turned white after the scanner loaded** (reported in [#325](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/325))
  - Once the config arrived, the web scanner filled every tag the listener hadn't colored with white and treated it as the listener's choice, hiding the tag colors set in admin. Choosing any tag color then saved those whites to the account, so every device signed in to it showed white. Colors set in admin now apply, and the saved whites are ignored. A white picked on purpose is kept.
- **Call uploads timing out on large databases**
  - The duplicate check that runs on every upload now uses an index on system, talkgroup and arrival time. On large databases it was scanning the calls table and running out of time, which logged an upload timeout on every affected call.
  - On existing PostgreSQL servers the index is built in the background after the server starts, without blocking startup or call uploads. On a large database the build can take a few minutes; calls keep uploading while it runs.
  - If a build is interrupted by a restart, the unfinished index is removed and rebuilt on the next start.
- **Directory watch frequencies a few hertz off**
  - Frequencies read from file names with `#HZ`, `#KHZ`, `#MHZ`, `#TGHZ`, `#TGKHZ` or `#TGMHZ` are now exact. Before, a file named `151.4000` was filed at 151,399,993 Hz on talkgroup 151399 instead of 151,400,000 Hz on talkgroup 151400, so one channel could land on a different talkgroup than expected.
  - Calls already in the database keep the values they were filed with.
- **A bad directory watch mask could stop the server**
  - A mask that isn't a valid pattern (for example `[#DATE]`) or that has extra parentheses no longer crashes the server when a recording arrives. The recording stays in the folder and the log says what is wrong with the mask.
  - Saving a directory watch with such a mask is refused, with a message naming the directory and the problem. Write literal brackets or parentheses with a backslash, for example `\[#TG\]`. This applies to **Admin → Directory Watch**, config imports and Copilot.
  - A mask like `[#TG]` that saved but never matched anything is also refused now, instead of silently filing nothing.
  - A mask already saved that can't be read is reported in the log when the directory watch starts.
- **`#UNITLBL` in directory watch masks did nothing**
  - Unit labels read from file names with `#UNITLBL` are now applied to the call. Before, the token was never read.
- **Directory watches with an apostrophe in the folder or mask couldn't be saved**
  - A folder path or mask containing `'` now saves normally.
- **Admin save errors showed only a generic message**
  - When the server refuses a save and explains why, the admin page now shows that explanation instead of a generic HTTP error.
- **Transcription API keys replaced by stale saves** (from Bones's [#320](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/320))
  - The Transcription panel only sends a provider key when it was changed, so a stale or blank form can no longer replace a working key and cause 401 errors from the provider.
  - Saves of the whole config from the import and password tools keep the stored transcription, OpenAI and Mapbox keys. Config imports ignore blank keys.
  - Key changes are logged with a short fingerprint, never the key itself, so an unexpected change can be traced.
- **Options and Settings were hard to read**
  - Each setting's control now sits right next to its name and description instead of at the far edge of the screen, so it's clear which setting a control changes. Rows are separated and highlight on hover, and the page no longer stretches across very wide monitors.
  - Text fields use the same outlined style as the rest of the admin pages.
  - The Test Email box and the Mapping diagnostics box no longer stick out past the edge of the page.
  - On phones each setting stacks: name, description, then the control.
- **Server signed out of its relay account on its own**
  - Saving the config from the admin page or a config import erased the stored relay sign-in, so the server dropped back to signed out. Config saves now leave the sign-in alone. Only **Sign out** ends it.
  - The admin page no longer shows the server as signed out while the relay can't be reached. A failed refresh is retried every minute instead of every 10 minutes.
- **Public API dialog labels overlapping the text** (from Bones's [#311](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/311))
  - Field labels in the Public API dialog no longer collide with their placeholder text, and the dialog uses the ThinLine LCD look.

---

## Version 26.11.09 - Released November 20, 2026

### Fixed

- **Dropped connections held open for 5 minutes**
  - A listener whose connection drops without closing (for example a phone that loses signal or a tunnel that stops passing traffic) is now disconnected after 90 seconds without an answer to the server's pings, instead of 5 minutes.
  - Calls are no longer sent into a dead connection for up to 5 minutes, and the dropped connection stops counting toward the user's connection limit sooner.
  - Listeners on the PIN sign-in screen of a restricted server still have 5 minutes to sign in.

---

## Version 26.11.08 - Released November 16, 2026

### Added

- **ThinLine Transcription (prepaid)**
  - New transcription provider under **Options → Transcription**, using this server's relay API key. No URL or separate key to set up.
  - Runs ThinLine's own fine-tuned model: Whisper large-v3 trained on public-safety radio traffic (unit numbers, 10-codes, street names and dispatch phrasing), hosted on dedicated GPU hardware.
  - Billed from prepaid credit at $0.03 per audio hour, per second of each recording with a 2-second minimum. Recordings longer than 30 seconds are transcribed in full.
  - Select **ThinLine Transcription (prepaid)** as the provider, then add credit. The card says so when the balance is empty, because calls aren't transcribed without credit.
  - The options card shows the balance and this month's and last month's usage, adds credit ($5, $10, $25, $50 or $100) through Stripe Checkout, and can recharge automatically with the saved card when the balance drops below a set amount.
  - When the balance runs out, transcription pauses (or falls back to the backup provider, if one is set) and resumes within a couple of minutes after credit is added.
  - Can also be chosen as the backup provider.

### Fixed

- **Listeners locked out by "too many connections"**
  - When a user is at their connection limit, a new connection now replaces their oldest one instead of being refused. Before, a phone that lost its connection (for example when switching networks) could stay counted for up to 5 minutes, so the app was refused when it reconnected.
  - A device that is replaced while still connected shows the connection limit message instead of reconnecting.
- **"10-4" mapped as house number 104**
  - A transcript that opens with "104" followed by words like "copy", "we'll" or "thank you" is read as a 10-4 acknowledgement, so it no longer drops a map pin at a 104 address. "104 en route" and "104 is at …" are still treated as unit 104.

---

## Version 26.11.07 - Released November 13, 2026

### Fixed

- **Subscribers whose PIN expired after paying**
  - Deleting a user group and moving its members to another group no longer clears their Stripe customer and subscription. Before, those users' renewals and trial conversions were not recorded, so their PINs expired even though Stripe was billing them.
  - Saving a user from **Admin → Users** only changes the Stripe fields when the editor sends them.
  - Stripe payment and subscription updates now find the user by their subscription or by their email in Stripe when the customer link is missing, and link the customer again.
- **Duplicate subscriptions at checkout**
  - A user whose subscription is still active in Stripe but no longer linked in ThinLine Radio is linked again at checkout and sent back to the scanner, instead of being charged for a second subscription. If that subscription has a payment problem, they are asked to use **Manage Billing**.
  - Customers who have subscribed before don't get a second free trial.

---

## Version 26.11.06 - Released November 9, 2026

### Added

- **Leave a user group out of server ad-free**
  - User groups have a **Leave out of server ad-free** setting in **Admin → User Groups**. Members of a group with it on are not covered by the server's ad-free and are not counted or billed as ad-free seats.
  - A user who is also in a group without the setting stays covered and is still counted.
  - The setting is included in config exports and imports.

---

## Version 26.11.05 - Released November 5, 2026

### Fixed

- **User group features and free group setting in the editor**
  - Reopening a user group in **Admin → User Groups** now shows its saved **Feature access** and **This is a free group** settings. Before, every feature showed as on and the free group box as off, even though the saved settings were working, and saving the group again turned every feature back on and cleared the free group setting.
  - Config exports now include each group's features and free group setting, and importing a config restores them. Older exports without features leave a group's features unchanged.
- **Expired access always offers a plan**
  - A user whose PIN has expired now sees **Pick a plan** when they sign in, even when their group has no billing. Before, users in a group without billing were locked out with nothing to choose.
  - **Continue free** moves them to the server's free sign-up plan (a sign-up group without billing) and they can listen again right away. **Choose a paid plan** opens the checkout as before.

---

## Version 26.11.04 - Released November 5, 2026

### Added

- **Choose which fields Radio Reference updates change**
  - Radio Reference updates on a system's **Network** tab have a **Fields to update** row with Label, Name, Group and Tag. Untick a field and applying leaves it as it is, so a server that uses tags for counties can update only the labels.
  - **Fill in** and **Named differently** only list talkgroups that differ in a ticked field.
  - Talkgroups added from **Missing** always get Radio Reference's label and name. With Group or Tag unticked, they get Unknown or Untagged, the same as auto-populate.
  - The choice is remembered in the browser. All four fields are ticked by default.

---

## Version 26.11.03 - Released November 5, 2026

### Fixed

- **Signing in on servers with a free group** (from Bones's [#310](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/310))
  - Signing in on a server that has a free group no longer leaves the user on the free tier. The scanner now sends the saved PIN when it connects, so owners and users in other groups get their own features.
  - Signing out on those servers goes back to listening as a free listener instead of showing the sign-in page.
- **Wrong tags in Radio Reference updates**
  - Radio Reference updates now offer Radio Reference's own tag for each talkgroup, such as Fire-Tac, Interop or Public Works. Before, on servers that tag talkgroups by county, every talkgroup could be offered the tag of the county that was named by hand, for example "Kent County (41)" for all of Michigan MPSCS.
  - Applying still uses an existing tag when its name only differs in capitals or spacing.

---

## Version 26.11.02 - Released November 4, 2026

### Fixed

- **Deleted user groups left on users**
  - Deleting a user group now removes it from every member. Before, the deleted group stayed on the user, so saving the user failed with "Invalid group in memberships", and a user whose only group was deleted got access to every system allowed by their own Systems setting.
  - Groups deleted before this update are removed from users when the server starts.
  - Saving a user no longer fails when one of their groups was deleted while the editor was open; the deleted group is skipped.
- **No systems for a user**
  - Unticking everything in a user's Systems picker now saves as no systems. Before, an empty selection showed and loaded back as **All systems**. The user editor shows "No systems" and the user list shows **Systems: None**.

---

## Version 26.11.01 - Released November 4, 2026

### Added

- **Feature access per user group and free listening** (from Bones's [#309](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/309))
  - Admin → User Groups has a **Feature access** section to turn off the live feed, archive search, the Channels picker, alerts, transcripts, stats, the map, settings, or the alerts side rail for a group. A user in more than one group gets every feature any of their groups allows.
  - Turned-off features stay in the tab bar with a lock. Opening one shows a blurred preview with **Upgrade to view**: free listeners go to sign-up, signed-in users go to their plan in Settings. The server also refuses those features, not just the page.
  - **This is a free group** lets visitors listen to that group's systems without signing in, even when listener sign-in is required. Free listeners get the group's delay on live audio, replay, and archive search, so a 30-minute delay on the free group holds every call back 30 minutes. Alerts, transcripts, stats and the map always need sign-in.
  - Free listeners see an **Upgrade** button and a one-time pop-up listing what a paid plan adds, which opens the sign-up plans.
  - Users whose group has alerts turned off no longer get alert push notifications.
- **Share links**
  - **Admin → Share Links** creates a link such as `https://your-server/l/abc123xyz0` that opens the scanner with no sign-in, limited to the channels you pick. Each link has its own delay, optional expiry date, and feature access (live feed only by default).
  - Links work on any server, including ones that don't require sign-in: the visitor only hears the link's channels. Turning a link off, editing it, or deleting it disconnects anyone listening on it, and an expired or turned-off link grants nothing.
  - The list shows how many people are listening on each link right now.
  - On a phone, the link opens a page with an **Open in the app** button that adds the shared scanner to the ThinLine Radio app, no account needed (requires the app update).
  - On phones, the mobile web page no longer shows billing or sign out to visitors who aren't signed in.
- **Public API for users (from Bones's #301)**
  - In **Admin → Users**, server owners can give a user API access and choose what it covers: server health, transcripts, and alert webhooks. Admins can see every key's usage and disable any key.
  - Users with access get an **API** button in the console to create and revoke keys and set up alert destinations: Slack, Discord, PagerDuty, their own verified email, or a custom HTTPS URL.
  - Health endpoints work with Uptime Kuma. Transcripts follow the user's channel access, delay, and plan. Keys are sent in a header only and limited to 120 requests a minute.
  - Webhooks only go to HTTPS addresses and never to private or local networks. API keys can't create other keys or change webhooks; that needs the signed-in account. See `docs/public-api.md`.
- **Server alerts to Slack, Discord, PagerDuty, email or your own endpoint** ([#102](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/102))
  - **Admin → Server Alerts** adds destinations that get every server alert at or above a minimum severity: no audio from a system or upload key, transcription and tone detection failures, SDRTrunk problems, and low disk space. Each destination has a **Send test** button. Admin push notifications work as before.
  - Outside monitors (cron jobs, watchdogs, Uptime Kuma, Grafana) can post an alert to `POST /api/server-alerts` with an alert key created on the same page. The body takes `source`, `severity`, `title`, `message`, `timestamp` and `metadata`; only `message` is required. Posted alerts show in System Health, go to system admins' phones, and go to the destinations. Each key is limited to 30 alerts a minute and is stored only as a hash.
  - **Low disk space:** the server checks the disk holding its folder every 10 minutes and alerts when free space drops below a threshold (10% by default, critical below half of it). The alert repeats daily while space stays low and clears once it recovers.
  - Webhooks only go to https addresses on the internet, never to private or local networks. Only system admins can manage server alerts; admin roles can't.
- **Dispatch alerts to chosen users and groups** ([#190](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/190))
  - **Admin → Dispatch Alerts** sends an alert straight to the people you pick, for example freelancers for a working fire. Choose user groups, individual people, or both. The page shows how many people and app devices the alert will reach before you send it, and asks you to confirm.
  - Each alert has a label (the notification heading, "Dispatch Alert" by default), an optional title, a message and a severity. Recipients get a push notification with the dispatch tone even if they haven't turned on alerts for any channel. Unverified and suspended users are skipped.
  - The alert shows in the **System** tab of the recipient's alerts in the app and on the web, marked as a dispatch with its label. Only the people it was sent to see it, and they don't see who else got it.
  - One dispatch tone is used for every dispatch alert, chosen from the bundled tones with a preview. Only system admins can change it.
  - System admins can send dispatch alerts. Admin roles can too if they have the new **Send dispatch alerts** permission, which the Admin Moderator preset includes. The **Sent** list records who sent each alert and how many people and devices it reached. Dispatch alerts don't appear in System Health or go to Server Alerts destinations.
- **Main systems and subsystems**
  - A big network like Ohio MARCS can be split into county systems and still take uploads on one system ID. Mark a system as a **main system** on the new **Network** tab of the system editor, then put each county system under it with **Part of main systems**.
  - A call uploaded to a main system's ID goes to the subsystem under it that has the call's talkgroup. Uploads straight to a subsystem's own ID still work as before. Listeners never see main systems.
  - A subsystem can be under more than one main system, for example a county shared by MARCS and a local system. For each talkgroup, pick which main system it belongs to, so the same talkgroup ID can go to different counties depending on which main system it was uploaded to.
  - Talkgroups that no subsystem has stay on the main system, and are only added there when Auto Populate is on for the main system. Calls through a main system never auto-populate into a subsystem.
  - Saving is refused, with a message naming the systems involved, when two systems share an ID or when two subsystems under the same main system have the same talkgroup.
  - Existing upload API keys keep working: a key limited to certain systems may upload to a main system's ID when it lists either the main system or the subsystem the call goes to. Thinline Core matches copies of a call sent to a main system's ID and to the subsystem's own ID as the same call.
  - No-audio alerts are turned off for main systems, since their calls are stored on the subsystems.
- **Radio Reference updates** ([#84](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/84))
  - On a system's **Network** tab, pick the state, county and Radio Reference system it follows. The server compares the system with Radio Reference every week, or right away with **Check now**. A main system's check covers its subsystems.
  - The review lists talkgroups that still look auto-populated and can be filled in from Radio Reference, talkgroups named differently from Radio Reference, Radio Reference talkgroups missing from the system (only in categories the system already uses), and talkgroups that aren't on Radio Reference.
  - Nothing changes until an admin picks items and applies them. Missing talkgroups can be added to whichever subsystem they belong in. Updates use the server's own groups and tags, learned from talkgroups that were already named, instead of Radio Reference's category names.
- **Suggest a correction on map incidents**
  - Each incident card on the Map has a **Suggest a correction** button. Pick what's wrong (the location, the incident type, both, or "not an incident"), search for or enter the right address, pick the right incident type, and add a note.
  - The suggestion goes to the geocode server for review with the original pin, the suggested one, the call's transcript, and the search area used to place it. Each user can send up to 30 an hour.
  - When a system admin moves, edits, or removes a pin, the change is sent for review the same way.

### Changed

- **New look for the listener page**
  - Channels, Alerts, Settings, Search, and the weather panels have a cleaner, more modern layout that keeps the scanner look.
  - Buttons, text boxes, dropdowns, checkboxes, switches, and pop-up messages use the theme colors and your accent color again. Some had fallen back to the default colors after the Angular Material update.
- **Transcript training**
  - Numbers no longer have to be written as digits. A transcript that spells a number out ("two", "fifty") can be submitted.

### Fixed

- **Map filters**
  - Picking a system or talkgroup on the Map could close the dropdown or ignore the click, so it took several tries. Map updates no longer rebuild the open dropdown.
  - After picking a system, the System dropdown listed only that system. It now keeps every system, so you can switch straight to another.
  - **Clear** now reloads all incidents after a system or talkgroup filter.
- **FOLLOW UP incidents**
  - Plate checks and unit status traffic were labeled FOLLOW UP. A call is now labeled FOLLOW UP only when the transcript says "follow up". A new `renature-calls` tool re-checks recent calls that already have the label.
- **Thinline Radio Core duplicate calls**
  - A site whose clock was off by a second or more could make a short call look like a separate key-up, so both copies were stored. Core now measures each site's clock offset and moves its times onto the server's clock before matching copies.
- **Thinline Radio Core waiting on a failed upload**
  - When the site Core asked for a call failed to upload it, the call (and any tone alerts on it) waited 45 seconds before another site's copy was asked for. Core now waits 15 seconds, and moves to the next copy right away when the site reports that its upload failed. Reporting failed uploads needs the updated SDRTrunk.
- **No alert when SDRTrunk was closed**
  - Closing SDRTrunk sends one last report saying it stopped, and the server took that as reporting being turned off on purpose, so no one was told the site was down. A site that was closed now raises the same **SDRTrunk offline** alert as one that crashed, once it has been quiet for 90 seconds, so a quick restart doesn't alert.
  - While a site stays down, the alert is raised again every 30 minutes. Set how often on the **SDR Health** page with **Remind every … min while a site is down**; 0 alerts once.
  - Each site on **SDR Health** has an alerts button to mute its alerts for 1, 4 or 24 hours, or turn them off until turned back on, for example while a site is being worked on. Muting closes the site's open alerts.
  - Sites that had already been quiet for more than a day when the server is upgraded start with their alerts off, so old sites don't all alert at once. Turn them back on from SDR Health.
  - After the server restarts, sites get 3 minutes to reconnect before they're called down.
- **Incident pin lookups timing out**
  - Address searches, street lookups, and transcript pin lookups now wait longer for the geocode server before giving up.

---

## Version 26.10.32 - Released October 30, 2026

### Fixed

- **Deleted API keys in SDR Health**
  - Deleting an API key now removes its SDR Health entry and dismisses its open SDRTrunk alerts. Before, a deleted key stayed in SDR Health with no name and could keep an "SDRTrunk offline" alert open.
  - An SDRTrunk still connected with a deleted key is disconnected, so it can't keep reporting under that key.
  - Entries left behind by keys deleted before this update are cleaned up when the server starts.

---

## Version 26.10.31 - Released October 30, 2026

### Fixed

- **Duplicate API keys**
  - A new API key could be saved more than once. After the first save the Admin → API Keys page kept the key without its id, so changing its systems, toggling it, reordering, or saving another key added it again. The page now picks up the saved id, and the server updates a key it already has instead of adding a copy, even from a page that was opened before the upgrade.
  - Deleting an API key while a newly added key had not been saved yet could leave the deleted key in place.

---

## Version 26.10.30 - Released October 30, 2026

### Fixed

- **Thinline Radio Core stall**
  - A call with back-to-back key-ups could be split apart and merged back together endlessly. This tied up Core, so SDRTrunk sites took turns showing **SDRTrunk offline**, upload requests went unanswered, and held calls arrived late. Calls are now split so the parts can't merge back.

---

## Version 26.10.29 - Released October 29, 2026

### Added

- **Thinline Radio Core (multi-site call selection)**
  - SDRTrunk sites with a **Thinline Radio Core** stream hold each recording and report it to the server as it starts and when it is ready, with its length and voice decode quality. The server groups every site's copy of the same transmission and asks only the best one to upload. The other copies are discarded, so listeners hear each call once.
  - The longest copy wins. When copies are the same length, the one with the cleaner decode wins.
  - Works with one site too: when a site hears the same call on more than one tower, Core keeps the best copy.
  - If a site loses its connection to the server, it uploads its held calls directly, so nothing is lost. A held call whose audio is mostly inside a call another site already delivered is dropped as a duplicate.
  - A very short best copy waits up to one second for other sites before it is chosen, so a fragment from one site cannot replace another site's full call.
  - Requires the Thinline Dynamic Solutions SDRTrunk build.
- **SDR Health (Admin)**
  - Live view of each connected SDRTrunk site: tuners, channels, streams, playlist, preferences, and a spectrum display in dB with channel markers.
  - Change tuner, channel, stream, and preference settings remotely, assign talkgroups to streams, and add or delete streams.
  - Each site decides what can be changed remotely under **User Preferences → Thinline Radio** in SDRTrunk.
- **Site Control & Thinline Core keys**
  - Admin → API Keys has separate **Uploads** and **Site Control & Thinline Core** tabs. These keys connect SDRTrunk for health, remote control and Thinline Core, and upload only the Core calls the server picks (or held calls while the site is disconnected).
- **SDRTrunk system alerts**
  - Control channel lost, tuner error, uploader error, sample overflow, and site offline alerts appear under a new **SDRTrunk** group.
- **Transcribe all calls**
  - Admin → Options → Transcription has a **Transcribe all calls** switch that transcribes every call on every system, not only talkgroups with alerts or auto-learn. Duration and tone-only skips still apply. Off by default; cloud transcription providers will cost more when it is on.
  - A talkgroup's **Exclude from transcription** setting skips that channel entirely.
- **Require listener sign-in**
  - Admin → Options has a **Require listener sign-in** switch. Creating users or turning on registration no longer locks the scanner by itself (#302).
  - Existing servers that already required sign-in keep it on after the upgrade. Importing an older backup or saving options without this setting keeps the current value.
- **Sort talkgroups by group**
  - The system talkgroup list has a **Sort by Group** button next to Sort A–Z, and a per-page choice of 50, 100, 200, 500, or All (#300). Talkgroup search also matches group names.

### Changed

- **Transcript training review**
  - An approval is blocked, with the reason shown, when the clip is over 30 seconds, has no spoken words, uses number words instead of digits, or abbreviates street types, directions, or "route". Problems show on each card and update as you edit.
  - The editing guide is updated to match these rules.

---

## Version 26.10.25 - Released October 25, 2026

### Added

- **Shared call classifications**
  - Admin → Call Natures can **Update from ThinLine** to download the shared category list. Categories you added on this server, such as local 10-codes, are kept, and map expire times are not changed. **Clear local classifications** removes the whole list.
- **Correct Pin address search**
  - Type an address and choose **Find**. One match moves the pin. Several matches are shown as A, B, C, D dots on the map and as a list. Pick one, then save.

### Changed

- **Alerts**
  - Dispatch cards are grouped by channel, with the call label, transcript, and a map when the call is pinned. The map and label fill in on the open card when mapping finishes.
  - **All** lists every radio-transmission alert the account can hear. **Mine** stays limited to alert preferences. **System** stays health alerts only.
  - The recent-alerts rail shows on the Transmissions tab only.
- **Stats**
  - Ranges are today, 24 hours, 7 days, and 30 days. The board shows call volume, incidents, tone-outs, channels, and call natures.

### Fixed

- **Alert sounds**
  - Saving Alerts → Preferences no longer clears custom notification sounds or pager playback.
- **Unspecified alarms**
  - When the radio does not say fire or burglary, the channel tag decides. A commercial alarm on a fire channel is a fire alarm.

---

## Version 26.10.20 - Released October 20, 2026

### Added

- **Remote settings management (Central Management)**
  - `GET /api/admin/options` returns the current options plus the server version. Credentials (API keys, passwords, secrets, tokens) are never returned; they appear as `{"set": true|false}`.
  - `PATCH /api/admin/options?compact=1` applies a partial update exactly as before but responds with only `{ok, version, options}` instead of the entire config (no users or systems in the response).
  - Central Management uses these with its existing admin-token handshake to view and edit settings on one server or push them to many servers at once. Behavior for local admins is unchanged.

- **Config backup to Central Management**
  - A server paired with Central Management now sends its full configuration (the same document config sync writes and the admin export contains) to Central Management after every configuration change, so CM can keep versioned snapshots and restore one.
  - Changes are coalesced: the push waits 30 seconds after the last change (never more than 5 minutes after the first) and is skipped when nothing differs from the last copy CM accepted. A baseline copy is also sent about 2 minutes after startup. The push is gzip-compressed and independent of the file-based **Config sync** setting.
  - Failures retry with backoff (1 to 15 minutes) and log at most every 15 minutes. A Central Management that does not support backups yet is rechecked hourly.
  - The export includes password hashes and credentials, exactly like config sync, so the Central Management database should be treated as sensitive.

- **Per-instance time zone**
  - New **Time Zone** option (Admin > Config > Options > General, IANA name such as `America/Chicago`). Call times in the web app (console, search, alerts, incident map), the time in tone/pre-alert push notifications, and the prune time use it. Empty keeps the old behavior (browser time zone in the web app, server time zone elsewhere).
  - Zone names are validated in the admin, over the options API and on import; an unknown name is rejected. The zone database is embedded in the binary, so it works on minimal hosts and containers.

- **Prune at a set time of day**
  - New **Prune Time** option (24-hour `HH:MM`, in the instance time zone). When set, the database prune runs once a day at that time instead of at startup and every hour. Instances that share a host can be given different times so they do not all prune together.
  - A restart does not trigger a catch-up prune outside the slot. Two prunes never overlap. Leave the option empty to keep the previous behavior.
  - Both options can be pushed from Central Management with no restart.

---

## Version 26.10.11 - Released October 10, 2026

### Added

- **Hidden channels**
  - New **Hidden** toggle on each talkgroup in the admin. A hidden talkgroup is removed from the channel list users see (live feed, channel selection, available channels) and new calls for it are dropped at ingest.
  - The talkgroup itself stays in the database, so every existing call, transcript and alert for it is kept. Deleting a talkgroup removes all of those, so use Hidden to retire a channel, for example one that has gone encrypted.
  - Turn the toggle off to bring the channel back.

---

## Version 26.10.10 - Released October 10, 2026

### Fixed

- **Dispatch voice calls skipped as "tone-only"**
  - Tone removal before transcription mistook a dispatcher's steady vowel pitch (200-650 Hz) for a sustained tone. The voice left after the last "tone" fell under 2 seconds, so the whole call was skipped and never transcribed. The tones that came before it then had no voice call to attach to.
  - A frame now only counts as a tone when its energy sits in a few narrow spectral peaks, which pure paging tones do and speech does not.
  - Whether a clip still has speech is now decided by measuring the audio left after the tones are cut, not by the time after the last tone. Real speech before a late or steady tone is no longer thrown away.
- **Tone pages transcribed as "YOU" / "THANK YOU"**
  - After the tones are removed, a clip with no speech left (only silence and static) is no longer sent to speech-to-text, which was inventing filler words from it.
- **Tone alerts fired on filler instead of waiting for the voice call**
  - A tone clip of 3 seconds or more whose transcript was filler was treated as a real voice call, so the alert fired right away with that filler and the actual dispatch got no tones. It now stays pending until the real voice call arrives.
  - If no voice call arrives within 60 seconds, the alert's transcript is `TONES DETECTED - NO VOICE CALL AVAILABLE` instead of the filler text sent to Tones To Active.

---

## Version 26.10.01 - Released October 6, 2026

### Changed

- **Web scanner matches the mobile HUD**
  - Glass display with a tag-colored backlight, annunciator flags (LIVE, SCAN, RX, HOLD SYS, HOLD TG, PAUSE), a signal meter, and the system, tag, TGID, and unit lines.
  - While the live feed is searching, the display walks each enabled talkgroup. A segmented sweep bar runs left to right, the same direction as the phone.
  - The keypad uses the same glass keys as the mobile scanner.
- **Audio conversion is plain AAC**
  - Admin → Options offers Disabled or Enabled. The normalization modes and the voice-filter chain are gone. Incoming audio is stored as AAC m4a. Dispatch tones are still removed before transcription.
  - The transcription audio-enhancement toggle is removed. Audio is no longer denoised or compressed with ffmpeg before speech-to-text.
- **Web fonts are self-hosted**
  - The scanner no longer loads fonts from a third party, and the unused Stripe.js script tag is gone.

### Fixed

- **Expired admin session away from localhost**
  - A stale admin token now returns 401 instead of 403, so the mobile app can send the admin back through sign-in.

---

## Version 26.09.24 - Released September 21, 2026

### Changed

- **Scanner boot message stays hidden**
  - "Loading ThinLine Radio…" no longer flashes above the scanner while the client starts. The message only appears if the page still has not started after recovery.

---

## Version 26.09.23 - Released September 21, 2026

### Fixed

- **Chrome OS / Chromebox blank screen (`Object.hasOwn is not a function`)**
  - Angular 22 chunks call `Object.hasOwn`, which older Chrome OS does not have. The scanner never boots (white, then black after 26.09.22). A small polyfill now runs in `index.html` before those chunks.
  - Stale-bundle recovery is keyed to this version so a Chromebox that already ran 26.09.22 recovery is not left executing a no-op JS chunk.

---

## Version 26.09.22 - Released September 21, 2026

### Fixed

- **Chrome OS / Chromebox white screen on the public scanner**
  - Chrome OS often installs the scanner as a PWA. After a deploy the service worker still had the previous `index.html`, which requested hashed JS files that no longer exist, so Angular never booted and Material's light canvas stayed white. Missing JS now returns a recovery script that unregisters the worker and reloads.
  - Manifest orientation is `any` instead of `portrait` so landscape Chromeboxes are not locked.
  - Chrome OS is never treated as the mobile-only hub, even when the UA also says Android.
  - `html`/`body` use the dark scanner background so a failed boot is not a white page.

---

## Version 26.09.21 - Released September 21, 2026

### Changed

- **Cloudflare and AssemblyAI transcription send without a worker pool**
  - Those cloud STT jobs are dispatched as calls arrive instead of waiting on local transcription threads. Local Whisper still uses the worker pool because of VRAM limits.
  - Fixes morning backlog on busy servers where two workers sat behind 2–5 minute Cloudflare hangs.

---

## Version 26.09.20 - Released September 20, 2026

### Added

- **Relay billing roster** (`GET /api/relay/billing-roster`)
  - Authenticated with the relay API key. Returns opaque user ids plus subscription, suspended, expired, and billing-required flags so the relay can bill ad-free seats. Count is calculated on the relay, not here.
  - Ad-free is a separate relay plan. It does not include push or geocoding.
  - Existing admin-overridden ad-free servers keep ads off and can still start a paid Ad-free checkout to convert, except AlertPage and Ohio Radio Scanner Network which stay complimentary with no convert-by date.
  - Other complimentary Ad-free operators are asked to convert by September 30, 2026. Ads are not auto-cut on that date.
  - Ad-free roster billing is $25/mo minimum. Every seat is billed at the Volume rate for that roster size ($0.50 down to $0.20).

---

## Version 26.09.15 - Released September 15, 2026

### Added

- **Profanity filter on transcripts and alerts**
  - After transcription (local STT and Hydra), foul language is masked before the transcript is saved and before alert/push notifications are sent.
  - Whole-word matching so dispatch terms such as assault, assignment, passenger, and street names are not changed.
  - On by default. Admin → Transcription → Quality can turn it off or add extra blocked words.
- **Backup transcription provider**
  - Admin → Transcription → Provider can set a backup STT engine. When the primary call fails (Cloudflare GPU OOM, API 5xx, timeouts), the same audio is sent to the backup. Truncated/invalid audio is not retried. Credentials for both providers show on that page.
- **Configurable web UI accent color**
  - Ember red is still the default. Admins can change the public scanner primary color under Options → Branding (presets or custom hex). Listeners can override it for themselves in Settings → Appearance, or follow the site default.
  - Volume slider, listeners, queue, Transmissions/Channels tabs, weather card, and other scanner chrome follow the chosen color.

### Changed

- **Radio Reference credentials moved to Tools**
  - Username, password, and enable toggle now live under Admin → Tools → Radio Reference, with the import flow. Removed from Options → Integrations.

### Fixed

- **Scanner LCD — keypad jumps when a talkgroup comes up**
  - Scanning row, transcript box, talkgroup card, and LIVE/DELAYED slot now keep a reserved height. Going from SCANNING to a live talkgroup (and back) no longer shoves the keypad and weather widget.
  - Alert cards: keyword chip no longer overlaps the date/time on narrow screens; channel sits on the next line and the play control stays on the right.
  - Search results table fills the remaining Transmissions panel instead of stopping at a 20-row viewport.

---

## Version 26.09.07 - Released September 6, 2026

### Added

- **Profanity filter on transcripts and alerts**
  - After transcription (local STT and Hydra), foul language is masked before the transcript is saved and before alert/push notifications are sent.
  - Whole-word matching so dispatch terms such as assault, assignment, passenger, and street names are not changed.
  - On by default. Admin → Transcription → Quality can turn it off or add extra blocked words.

### Fixed

- **Scanner LCD — keypad jumps when a talkgroup comes up**
  - Scanning row, transcript box, talkgroup card, and LIVE/DELAYED slot now keep a reserved height. Going from SCANNING to a live talkgroup (and back) no longer shoves the keypad and weather widget.
  - Alert cards: keyword chip no longer overlaps the date/time on narrow screens; channel sits on the next line and the play control stays on the right.
  - Search results table fills the remaining Transmissions panel instead of stopping at a 20-row viewport.

---

## Version 26.09.06 - Released September 5, 2026

### Fixed

- **Duplicate detection — soft RID on radio-timestamp pass**
  - Radio-timestamp last pass again treats known different unit/radio IDs as not duplicates (same rule as arrival matching). Prevents dropping a second talker whose P25 timestamp falls within the window of a prior call on the same talkgroup.

## Version 26.09.05 - Released September 5, 2026

### Fixed

- **Duplicate detection — hybrid RID handling**
  - **Arrival** passes (cache + DB): soft radio-ID guard — known different unit IDs are kept so distinct talkers that finish uploading together are not collapsed.
  - **Radio-timestamp** last pass: ignores RID so same-PTT multi-site copies that disagree on radio ID still drop. Feeder and API key are never part of matching.
  - Admin Audio Settings copy updated.

- **Livefeed — patched calls stream as one talkgroup**
  - Formal P25 `patches` no longer fan in as a PATCH-style multi-match to the client. The server picks **one** enabled talkgroup from primary ∪ patches (prefer primary), clears `patches` on the outbound payload, and sends a single CALL. Avoid on the primary stops hearing it as that TG; another selected patch member can still receive it once as that member.

- **Livefeed — universal cross-talkgroup emit dedupe**
  - When the same PTT is uploaded as separate calls on different talkgroups (same system, same `source`, same radio timestamp), each livefeed client is streamed **once** within a short window. Soft when source is missing (analog / unknown unit). Applies to every system — not limited to a specific county or talkgroup set. Calls remain stored for search/history.

- **Duplicate detection — radio timestamp last pass**
  - After arrival-time cache/DB checks, a final pass drops same system/talkgroup uploads whose **radio (P25) timestamp** falls within `duplicateRadioTimestampWindow` (default **1200 ms**; 0 disables). Admin Audio Settings exposes the new control.

- **Transcript collector — public self-serve key page removed**
  - Visitors on `transcripts.thinlineds.com` can browse and download training data, but `/register` no longer mints a key. System admins still request a key from the TLR Transcripts UI to send training clips.

### Added

- **Mobile — Server admin (system admins)**
  - Scanner Management → scanner settings now has a **Server admin** section for system admins. Systems expand to show their talkgroups. Groups edit talkgroup access and delays. Users open a management screen (profile, group, subscription status, PIN expiration, group/system admin, verified, suspend, password, delete). Uses PIN SSO and merge-only APIs so phones are not IP-locked to `/admin` and full system saves are not required.

### Changed

- **Scanner client — Signal UI**
  - End-user scanner, incident map, auth/onboarding, and group-admin now use the Signal design system (obsidian, ember, Inter / Space Grotesk). The LCD/hardware look is gone. `/admin` is unchanged.
  - Alerts list uses keyword-colored chips, glass cards, and a filled Play control so matches are easier to scan.

- **Coverage map rebuilds when operators change coverage**
  - `www.thinlineradio.com/coverage` now serves a live `/data/coverage.json` from the public directory instead of a dated snapshot. Saving coverage (or registering / going private) invalidates the cache so the map updates on the next load.

---

## Version 26.08.31 - Released August 31, 2026

### Fixed

- **New systems/talkgroups enabled by default / out-of-plan traffic (#283)**
  - User groups now have an **Auto-enable new systems / talkgroups** toggle (default off). When off, saving freezes All / `*` access to the systems and talkgroups that exist today so later additions stay out of the group until granted.
  - On startup, existing `talkgroups: "*"` grants are expanded to explicit talkgroup lists when auto-enable is off (empty All is left alone so private systems are not auto-added).
  - Livefeed maps are scrubbed against the client's scoped systems so stale enabled keys cannot play traffic outside the usergroup plan.
  - Web and mobile default newly scoped channels off unless the usergroup toggle is on; re-adding a system no longer restores stale `active: true` from local storage.

### Added

- **User Groups — Auto-enable new systems / talkgroups**
  - Admin checkbox on create/edit group. When on, wildcards keep including future channels and clients may turn them on by default.

---

## Version 26.08.30 - Released August 29, 2026

### Fixed

- **Incident map — geocoding silently disabled by a blank relay gateway URL**
  - The server only geocodes when the relay's `/api/geocode/status` poll returns both an active subscription **and** a gateway URL. When the relay briefly returned an active status with an empty `gateway_url` (e.g. a missing `nominatim_gateway_*` config on a relay node), the server stopped attempting geocodes entirely — no attempts, no errors — so maps stopped gaining pins fleet-wide.
  - The server now caches the last-known-good gateway URL and access-granting subscription status and seeds them at startup, so a transient relay misconfiguration or restart no longer disables geocoding. A blank gateway URL is never written over a good one; the live 2-minute poll and the gateway's own per-key allow-list still correct a genuinely lapsed subscription.

### Changed

- **Incident map — keyless basemaps**
  - Light basemap now uses OpenStreetMap and dark uses ESRI World Dark Gray after CARTO began requiring an API key (which produced watermarked tiles). Client attribution and per-style zoom limits updated accordingly.
  - Map tile URLs carry a version-based `?v=` cache-bust so browsers drop tiles cached from the previous provider.

---

## Version 26.08.21 - Released August 21, 2026

### Added

- **Admin — live listeners roster (#270)**
  - Operations → **Listeners** shows live WebSocket sessions grouped by user (anonymous bucket included), with multi-device counts and ~5s refresh.
  - Users table shows a **Listening** chip when an account is online.

- **Admin — Systems list and reorder (#282)**
  - **Systems** opens a searchable list instead of jumping into the first system.
  - Drag-and-drop and Sort A–Z persist via `PUT /api/admin/systems/order`; order-only saves no longer clear unsaved system field edits.

- **Playback — multi-talkgroup filters and duration (#275)**
  - Archive search can multi-select talkgroups on one system; results include a **Duration** column.
  - System / talkgroup / group / tag pickers use a scrollable LCD dialog with filter (replacing viewport-clipped menus).

- **Playback — unit alias display (#280)**
  - Now-playing, recent, and archive show units as `alias | radio ID` (or ID alone) and keep live unit updates in sync across multi-source calls.

### Changed

- **Client — Angular application builder**
  - Migrated from deprecated `@angular-devkit/build-angular:browser` (Webpack) to `@angular/build:application` (esbuild).
  - Kept `outputPath.browser` empty so production assets still land in `server/webapp` for Go embed/Docker.

- **Client — Sass module imports**
  - Replaced deprecated Sass `@import` with `@use` / `@forward` for shared tokens, mixins, and global styles; Google Fonts load via `index.html` instead of Sass `@import url`.

- **Admin Users — status chips and group column (#269)**
  - PIN column removed from the table; PIN / account expiry and other states show as status chips.
  - Group column sits closer to User so Status has room; group name comes from `GET /api/admin/users` as `userGroupName` (no wait on a second `/groups` call); redundant Group **Admin** badge removed.

- **Ingest — per-system Auto Populate (#277)**
  - Talkgroups auto-create only when that system’s Auto Populate is on; global Auto Populate still creates unknown systems only.

### Fixed

- **Auth — Turnstile widget lifecycle (#259)**
  - Shared `RdioScannerTurnstileComponent` + script service; login, registration, and group-admin each own a widget with distinct actions (`user_login`, `user_registration`, `group_admin_login`).
  - Email-verification → full registration form remounts Turnstile so Sign Up is no longer stuck disabled.
  - Invitation CAPTCHA skip uses server access-code `type` (not format guessing); Sign Up no longer checks a nonexistent `invitationCode` control.
  - Signup email OTP is consumed only after account creation succeeds (CAPTCHA failure no longer burns the code).
  - Siteverify uses an HTTP timeout and checks action/hostname; enabling Turnstile without both keys is rejected.

- **Docker / CI — Node pin for Angular 22**
  - Client build stage and workflow now use Node **22.23** (Angular CLI requires ≥22.22.3); `node:22.12` was failing `npm run build` with exit code 3.

- **Duplicate detection — arrival-time cache (#278)**
  - Keeps arrival-time-only dedup (no PCM hash / radio timestamp restore).
  - Cache no longer slides its 1s window on hits; similar audio duration is required so busy talkgroups are not sticky-blocked.

- **Alert preferences — tone alerts stuck on “Admin must enable” (#272)**
  - With bulk tone detection off, leftover bulk tag IDs no longer force-clear per-talkgroup `toneDetectionEnabled` on every system save.

---

## Version 26.08.8 - Released August 6, 2026

### Fixed

- **Docker / CI client build — missing admin Central Management panel**
  - `.gitignore` was matching any `central-management/` folder, so the admin Operations “leave CM” component was never published to git and Docker `npm run build` failed with a misleading NgModule error.
  - Ignore is now rooted at `/central-management/` (the separate CM repo only); the admin component is tracked.

---

## Version 26.08.7 - Released August 6, 2026

### Fixed

- **Transcripts — pagination clipped**
  - Prev / Next and the “Showing …” label no longer sit inside the scrollable list; they stay pinned below the list with padding so buttons are not cut off at the panel bottom.

---

## Version 26.08.6 - Released August 6, 2026

### Changed

- **Client — Angular 21**
  - Upgraded the scanner web client and Angular Material stack to Angular 21.

- **Incident mapping — master enable switch**
  - Options → Incident Mapping adds **Enable incident mapping**. When off, the Map tab is hidden and mapping work does not run for listeners.
  - Defaults **off** for new installs; existing installs that already have geo / mapping setup keep it **on**.

- **Transcription — live feature gating**
  - Turning transcription off now immediately hides Alerts, Transcripts, and Stats in the player (and related console tabs), without requiring a reload.
  - Fixed partial options updates so nested transcription config could not overwrite the flat `transcriptionEnabled` flag.

---

## Version 26.08.5 - Released August 5, 2026

### Added

- **Call natures — opt-in phrase learning (#263)**
  - Mapping toggle **Suggest phrases from transcripts** (default off) queues radio/CAD-style candidates for Accept / Dismiss under each call nature, with optional **Scan recent transcripts** backfill.
  - Min sightings configurable; Accept appends the phrase and refreshes the match cache.

- **Unit aliases — Accept / Dismiss review (#266)**
  - Consistent P25 aliases still auto-add to Units / Source; OpenAI / conflict / unknown suggestions queue on the system Units panel for Accept / Dismiss, with optional history scan.
  - Empty “tags to enable” now enables auto-learn on all talkgroups (selected tags remain a restrictor).

- **Admin Users — bulk delete and last-login sort (#268)**
  - Multi-select **Delete selected** with the same transactional cleanup as single delete; refuses to remove the last system administrator.
  - Sort by name or last login (newest / oldest); API returns numeric `lastLoginAt`.

### Fixed

- **Channels — talkgroup labels truncated (#262 / #265)**
  - Channel Selection sizes talkgroup columns from container width and defaults to a readable single-column list beside the systems rail.

- **Signup — email locked empty after access/invite code (#261 / #264)**
  - Generic access/invite codes no longer mark Email as Verified/readonly when no address was bound; users can type an email after Validate.

- **Call natures — admin phrases silently dropped on save (#260 / #263)**
  - Manual phrase saves no longer run through the auto-mining acceptability filter; pending Add-phrase text is committed on Save.

- **Multi-tier — mobile subscribe / unpaid checkout**
  - Account API exposes unpaid self-billable memberships (`unpaidCheckoutItems`) so mobile hub / subscribe can bill paid tiers even when the primary group is free.
  - Checkout / settings / mobile-web-hub UX updated for multi-tier unpaid plans.

---

## Version 26.08.1 - Released August 1, 2026

### Fixed

- **Auth signup — multi-tier plan selection gate**
  - Single public paid group no longer blocks Register with “choose a plan” when the form has no plan radios; plan choice stays on `/setup/plan` after account creation.
  - Explicit tier/plan selection is required only when two or more public tiers exist (matches the server). Selecting a paid tier with one pricing option auto-picks it; misconfigured paid tiers show a clear warning.

---

## Version 26.07.27 - Released July 27, 2026

### Fixed

- **Multi-tier signup and admin group memberships (#254 / #257)**
  - Live `auth-screen` signup now lists every public tier, supports multi-select with primary + per-paid plan, and submits `groupIds` / `primaryGroupId` (plus combined Stripe checkout for paid tiers).
  - When more than one public tier exists, registration requires an explicit tier selection instead of silently assigning a single public group.
  - Admin user editor persists `userGroupIds` on save/reload, returns memberships from both user-list endpoints, and no longer shows success when the follow-up reload fails.
  - Self-service `/api/subscription/groups/add` and `/remove` check persistence errors, re-read Stripe after item changes, enforce `MaxUsers`, return canonical `groupIds`, refresh scoped sessions, and serialize per-user tier mutations.

### Changed

- **README — SDRTrunk**
  - Documented that SDRTrunk supports API ingest (#256).

---

## Version 26.07.26 - Released July 26, 2026

### Added

- **Incident mapping — geocode-anchor gate (chatter tax)**
  - Before calling nominatim-gateway `/transcript`, TLR now requires a real geocode cue: house+street, numbered route (including `IH`/`LOOP`), typed intersection, or gazetteer place — not bare `STREET` mentions or “en route” status chatter alone.
  - Cuts wasted gateway quota on MISRN-style clear/status traffic while still sending real address dispatches.

### Fixed

- **Incident mapping — SE↔SOUTHEAST (and all abbrev expansions) false rejects**
  - Gateway hits like `6246 MINES ROAD SOUTHEAST` were discarded when STT said `SE`, so Trumbull/Howland calls showed no map pin despite a successful geocode.
  - Alignment now canonicalizes address and transcript together (`SE`≡`SOUTHEAST`, `RD`≡`ROAD`, `AVE`≡`AVENUE`, `N`≡`NORTH`, spaced quadrants, etc.) so OSM/gateway expansions never fail a spoken match.
  - Fabricated streets that were never spoken still reject.

---

## Version 26.07.25 - Released July 26, 2026

### Fixed

- **Web auth — mobile login/signup layout and scrolling**
  - Login/signup is usable on phones: no forced horizontal scroll from the desktop scanner shell (`min-width: 1160px`), and document vertical scroll works while auth is shown.
  - Auth card is edge-to-edge on small screens; tabs use a shorter **Groups** label; Turnstile and registration loading states are clearer.
  - Sign In stays available immediately (not blocked behind registration-settings load).

---

## Version 26.07.24 - Released July 25, 2026

### Added

- **Call natures — per-category force expiry**
  - Each call-nature category now has a **Force expire (minutes)** setting (`0` = never), edited from the admin **Options → Incident Mapping → Call Natures** section.
  - Incidents in a category with a force-expire value are removed from the live incident map that many minutes after dispatch, **overriding** the viewer's selected time range.
  - Category cards show an **Expires *N* min** badge. Disabled categories never expire incidents. Blank natures (shown on the map as `UNKNOWN PROBLEM`) expire when the `UNKNOWN PROBLEM` category has a force-expire value.
  - Value is clamped server-side to `0–10080` (7 days); a `since`-less `/api/incidents` request is floored to a 31-day scan window so expiry cannot turn it into a full-history table scan.

- **Incident map — system-admin pin corrections and removal**
  - System admins (and the admin console) can **correct** a pin's address, nature, and location, or **remove** the plot entirely, from the incident popup on the map.
  - **Correct Pin** opens an inline editor with **click-to-place** repositioning on the map; **Remove Pin** clears the map plot while keeping the call and its audio.
  - Backed by `PUT`/`DELETE /api/incidents/pin/{callId}`, gated to system-admin users (or the admin token); corrections are stored with `manual`/`admin` status so they survive the map filter and are distinguishable from geocoded pins.

- **Learned tone patterns — play dispatch audio**
  - In **Systems → Talkgroups → Analyze tone history**, each learned tone pattern (e.g. a learned A/B pair) now has a **play/stop** control on its transcript samples so an operator can hear the dispatch tone-out and name the tone set correctly before adding it.
  - Patterns whose calls have no transcript (tone-only) get a single **Play dispatch audio** button that plays a representative call.
  - Audio streams from the existing admin `/api/admin/call-audio/{callId}` endpoint; playback stops automatically when re-analyzing, adding the tone set, or leaving the editor.

- **Admin → Users — filter by group, subscription, and status** (#236)
  - Mat-select filters for user group, Stripe subscription state, and account/PIN/verification status, plus Clear filters.
  - Admin users API now returns `accountExpiresAt` for status filtering.

- **Admin → Systems — persist drag-and-drop order** (#233)
  - Reordering systems saves via `PUT /api/admin/systems/order` (manual Save and auto-save).

### Fixed

- **Transcription — hallucination Auto-removal mode never fired** (#231)
  - Admin UI saves `auto-remove` / `learning`, but the server only auto-added when mode was exactly `auto`.
  - Server now accepts UI values (and legacy `auto` / `manual`); single-system installs no longer require two systems to promote a pattern.
  - Help text / recommended confidence thresholds aligned with the real 0–10 score scale.

- **Alerts — talkgroup / tone alerts missing from Alerts tab** (#229)
  - Tone pre-alerts now persist an `alerts` row (and WS notify) so the console Alerts tab matches phone push.
  - Client fetch race no longer advances `lastFetchTime` on empty results; WS/tab open does a full refresh.

- **Auth — Cloudflare Turnstile `timeout-or-duplicate`** (#239)
  - Login no longer reuses single-use Turnstile tokens (including sessionStorage); token cleared on submit and widget reset after failures.

- **Admin — confirm before destructive deletes** (#228, #241)
  - Delete actions across admin config (including systems) require confirmation / type-to-confirm where appropriate.

- **Admin → Alerts — date/time mashup** (#242)
  - Alert timestamps use a dedicated formatter so date and time no longer collide in the UI.

- **Admin → Systems — invalid talkgroup on edit** (#248)
  - Talkgroup mat-select options restored correctly when editing (cached groupIds).

- **Admin → Options — auto-learn tone field labels** (#232)
  - Auto-learn duration/threshold labels remain visible (external labels; removed unsupported `floatLabel="never"` that broke production builds).

- **Transcription — AssemblyAI speech model** (#237)
  - Speech model is free-text; blank or deprecated values omit `speech_models` so AssemblyAI uses its current default.

- **Incident mapping — phonetic unit / crime-code false pins**
  - Transcripts like unit/crime-code radio traffic (`OVER 2 KING KING ROBBER …`) no longer geocode through Nominatim into invented streets.
  - Gateway hits that look like phonetic-alphabet-only “streets” or misaligned extracts are rejected.

---

## Version 26.07.23 - Released July 20, 2026

### Fixed

- **Transcription — tone removal before STT**
  - Re-enabled cutting sustained dispatch tones out of audio before Whisper/Gemini.
  - Clips with less than ~2s of audio remaining after tone removal are skipped (tone-only; no hallucinated “beep” transcripts).

- **Transcription — min call duration bypass for tone channels**
  - Talkgroups with **Tone Detection** enabled now bypass the global minimum call duration, same as **Alerting talkgroup**.
  - Short voice follow-ups after a tone page (e.g. Champion Off Duty + brief dispatch) can be transcribed again.
  - Tone-only clips are still skipped after tone removal when almost no speech remains.

---

## Version 26.07.22 - Released July 20, 2026

### Fixed

- **Release packaging — web UI embedded correctly**
  - 26.07.21 packages could ship without `webapp/index.html`, so the public site returned **HTTP 404** while call-upload (mobile) still worked.
  - Rebuild ships a complete Angular webapp; use this release on production instead of 26.07.21.

---

## Version 26.07.21 - Released July 20, 2026

### Fixed

- **Incident mapping — drop blank natures with “UNKNOWN PROBLEM” suppress**
  - The map UI labels calls with no nature as **UNKNOWN PROBLEM**, but the suppress toggle only matched the explicit labels (`UNKNOWN PROBLEM`, `UNKNOWN PROBLEM/UNCLASSIFIED`, etc.).
  - Blank / unclassified natures are now treated the same: when **Drop UNKNOWN PROBLEM from map and geocoding** is enabled, they are not geocoded and do not receive a map pin.
  - Admin help text updated to mention blank natures.

---

## Version 26.07.20 - Released July 19, 2026

### Fixed

- **Server — logs category migration no longer blocks startup**
  - Adding the logs `category` column no longer uses `ADD COLUMN ... NOT NULL DEFAULT` in one step (that form can rewrite the table and rebuild indexes).
  - On databases with very large log messages, that rewrite could fail with PostgreSQL `SQLSTATE 54000` (`index row requires N bytes, maximum size is 8191`) and prevent the server from starting.
  - The column is now added as nullable metadata-only, defaulted, backfilled in the background, then set `NOT NULL`. Invalid leftover logs indexes from failed concurrent builds are dropped before retrying the category index.

- **Server — safer late migrations on large PostgreSQL databases**
  - Late migrations retry on transient connection drops (`unexpected EOF`, recovery mode).
  - `callUnits.label` is added without a table-rewrite `NOT NULL DEFAULT` step.
  - Startup no longer builds incident indexes on the `calls` table (optional offline later). On very large `calls` tables, `CREATE INDEX calls_incident_status_idx` could segfault Postgres parallel workers and put the cluster into recovery.

---

## Version 26.07.19 - Released July 19, 2026

### Added

- **Incident mapping — smarter free geocoding (OSM → TIGER → Census)**
  - Local geocode chain tries imported OSM address points, TIGER/Line house-number interpolation, then the free **US Census** geocoder (cached per system) before giving up.
  - Dispatch-aware query tuning: city-noise stripping, state-route aliases, street-suffix variants, ASR typo maps (separate from admin STT corrections), and highway intersection bias.
  - Census matches outside the configured coverage radius are rejected.
  - Optional **Geocodify** API key (Admin → Incident Mapping) as a cached last-resort fallback for the local engine.

- **Incident mapping — TIGER/Line county import**
  - Import Census TIGER/Line ADDRFEAT segments per county for house-number interpolation along centerlines.

- **Incident mapping — local zero-cost engine (no OpenAI, no Google)**
  - New **Local** mapping engine that extracts and geocodes entirely inside ThinLine Radio with no external API calls or per-call costs. Selectable per server in Admin → Options → Incident Mapping (**External** OpenAI + Google remains the default).
  - Built-in **OpenStreetMap importer** (Overpass) seeds streets, address points, and named places per system from the configured Geo center/radius.
  - Rule-based extractor for addresses, intersections, natures, common names, and apt/unit — no LLM.
  - Local geocoder resolves coordinates from imported data (address point → intersection → street centroid). Shared guards still apply for highways, conversational noise, and officer narrative.
  - Console incident map uses **Leaflet** with light, dark, and satellite basemaps and custom tag-colored pins. Engine-specific external fields are hidden when Local is selected.

- **Incident mapping — transcript extract, geocode, and map display**
  - Geocoding pipeline runs after transcription when mapping is enabled; stores address and coordinates on calls.
  - Per-system and per-talkgroup mapping config, known streets/places, STT corrections, geocode cache, and address-point import.
  - Admin → Options → **Incident Mapping**; console **Map** tab and map-pin icons on alerts; `GET /api/incidents` and admin mapping APIs.

- **Incident mapping — call natures and unknown-pin control**
  - Admin → **Call Natures** panel for keyword/phrase classification used on map pins.
  - Optional **suppress unknown nature pins** toggle: when on, catch-all / unclassified natures skip geocode and map pins.

- **Incident mapping — talkgroup and tone-set location assignment**
  - Assign default locations for systems, talkgroups, and tone sets when transcripts lack a street address.

- **Admin → Thinline Radio Services**
  - Relay account sign-in, portal deep links to `https://app.thinlineradio.com`, live billing status refresh (poll + focus + post-checkout), and push-plan enforcement notice (effective **August 20, 2026**).
  - Relay billing webhook (`POST /api/webhook/relay-billing`) keeps TLR subscription state in sync after Stripe plan changes.

- **Admin → External Integrations — Gemini API key**
  - Shared Gemini key under Integrations (same stored field as transcription); saving the key alone does not enable STT or restart the transcription queue unless Gemini is the active provider.

- **Transcription — Gemini provider**
  - Gemini speech-to-text option alongside existing Whisper / Hydra paths.

- **Admin → Users — Per-system and per-API-key no-audio alert assignment**
  - Multi-select **systems** and **API keys** for which a non-admin user can **view** system no-audio and API key/uploader no-audio health alerts.
  - Optional **Push notifications** checkboxes apply only within those assignments (system admins still receive all health alert push).

- **Admin — Config import review**
  - Import/export config review and result dialogs with a clearer summary of what will be applied.

### Changed

- **Incident mapping — local engine is rules-only (vLLM removed)**
  - The **Local** mapping engine no longer calls a self-hosted vLLM/Ollama endpoint for transcript extraction. All local extraction runs through `ExtractLocal` (keyword lists, known streets/places, rule-based address parsers) plus `ApplyExtractGuards` dispatch gating.
  - Admin → Incident Mapping: removed **Local LLM endpoint** and **Local LLM model** fields; local engine label updated to reflect zero API and zero GPU cost.
  - Legacy `localLLMURL` / `localLLMModel` keys in saved config are ignored.

- **Incident mapping — nature label quality**
  - Nature labels are capped and must be anchored in the transcript (rejects invented natures when those words were not spoken).
  - Local keyword inference prefers the longest matching configured keyword.
  - OpenAI extraction prompt tightened: short labels only, no invented generic natures.

- **Incident mapping — address extraction robustness**
  - Better handling of suffixless street names, hyphen-glued house numbers, ambiguous first-token street matches, and unit-location chatter vs direct house+street phrasing.
  - Fuzzy homonym street snaps are blocked when they would pin the wrong road.

- **System alerts — no-audio visibility**
  - Non-admin no-audio alert visibility is now driven by admin-assigned system/API key lists on the user (`systemNoAudioAlertSystems`, `apiKeyNoAudioAlertApiKeys`), not scanner or group access scope.

- **Transcription — min call duration bypass**
  - Short calls bypass the minimum duration floor only for **alerting talkgroups**, not for user alert preferences alone (stops short non-alerting traffic from being transcribed).

- **Nominatim status polling**
  - Gateway status poll interval reduced from 15 minutes to 2 minutes for faster entitlement feedback in Thinline Radio Services.

### Fixed

- **Incident mapping — local address extraction**
  - Short house numbers and comma-separated STT phrasing extract correctly for map pins.
  - Extracted addresses snap to a known street when STT glues a locality onto a gazetteer name.
  - Built-in fireworks nature markers; caller-reported fireworks no longer mis-map to a generic fire nature.
  - Push routing for `no_audio` and `api_key_no_audio` alerts respects the same per-user assignments.

---

## Version 26.06.18 - Released June 18, 2026

### Added

- **System alerts — visibility, player UI, and per-user push**
  - Authenticated users can view system and API key no-audio health alerts via `GET /api/system-alerts` (read-only; dismiss still requires system admin). Manual notices visible to all authenticated users.
  - Player Alerts tab: **My alerts**, **System**, and **All** views when the user has system alert access; client-side search across my alerts and system alerts.
  - **Call/transcript alerts** (tone, keyword, transcript) in `GET /api/alerts` are filtered by user and group system/talkgroup access, matching the transcripts list and live call feed; push and preference paths honor the same scope.
  - System admins continue to receive push for all health alerts.
  - Admin → Users: **Push: System No Audio** and **Push: API Key No Audio** toggles for targeted push without full system admin access.

- **Player — Console Transmissions tab**
  - **Recent** and **Search** modes in the console Transmissions panel; archive search is embedded without leaving the console layout.

### Changed

- **Player — Compact alerts and transcripts UI**
  - Slimmer alert group expansion headers; keyword matches shown as separate outline tags (deduplicated, no glow).
  - Transcript alerts grouped with tone/keyword alerts in the Alerts tab.

- **Player — Search playback**
  - Archive search auto-advances through result lists in console and classic layouts; playback list stays in sync when infinite scroll loads more calls.

- **Player — Layout cleanup**
  - Removed duplicate legacy select component; console and classic player layouts mount exclusively (no dual DOM).

- **Player — Console layout**
  - New view uses three columns at full height: scanner LCD + controls (left), tab content such as Transmissions and Map (center), recent alerts (right). Side rails no longer stack above the tabs.

### Fixed

- **Admin — CSV talkgroup import**
  - Tags and groups are resolved by label before write, preventing duplicate-label errors when the client assigns provisional ids.
  - Talkgroup `groupIds` and `tagId` values are remapped to real database ids after groups/tags save.
  - Fixed talkgroup group-link cleanup comparing junction-table ids instead of group ids.

- **Call ingestion — auto-populate talkgroups**
  - Resolves group and tag ids from the database by label before linking new talkgroups, fixing FK errors when in-memory group ids (e.g. 4, 5) no longer exist in the DB.

- **Push notifications — Android pager alerts**
  - Suppresses conflicting FCM notification sound when a pager alert uses Telecom ringtone / auto-answer (iOS already omitted sound for pager alerts).

- **Alerts — keyword merge**
  - Case-insensitive deduplication when merging matched keywords on alert records.

---

## Version 26.06.17 - Released June 16, 2026

### Added

- **Admin — Per-system duplicate detection (Issue #225)**
  - Global **Disable Duplicate Detection** remains the master switch in Options → Audio Settings.
  - Each system can enable or disable duplicate suppression independently when global detection is on.
  - Configurable from Options (per-system table), and from individual system settings.
  - Existing systems default to enabled; partial system/Copilot saves preserve the setting.

---

## Version 26.06.16 - Released June 16, 2026

### Added

- **Admin — Per-system and per-talkgroup call retention**
  - Global **Prune Days** remains the default; systems and talkgroups can override retention (talkgroup → system → global).
  - Configurable from Options (per-system table), system settings, and individual talkgroup editors.

- **Admin — API key no-audio monitoring (Issue #171, phase 1)**
  - Per-API-key toggle and threshold for upload liveness alerts when global system health / no-audio options are enabled.
  - Tracks last successful ingest per key; raises `api_key_no_audio` system health alerts to system admins.

### Fixed

- **Admin — User Groups “Add System”**
  - Add System now works when systems list is empty, has placeholder rows, or stale entries; save validation and feedback improved.

- **Admin — Transcription confidence threshold**
  - Hallucination confidence threshold in Options now persists correctly (form, server config, and detector).

- **Server — API key no-audio monitoring**
  - Last-upload timestamp recorded only after successful ingest; global option toggles restart monitors without restart; alert dedup no longer collides on similar API key IDs; grace period no longer resets when unrelated keys are saved.

- **Admin — Call retention overrides**
  - Per-system retention from Options General panel saves correctly; partial system/Copilot saves no longer wipe retention settings on systems or talkgroups.

---

## Version 26.06.15 - Released June 10, 2026

### Fixed

- **Server — PostgreSQL bootstrap no longer re-runs on every restart**
  - Established databases (options table present) skip full schema DDL and index creation at boot instead of re-executing `calls_idx` and other bootstrap indexes on every cold start.
  - Fresh installs still run table DDL once, apply indexes outside the bootstrap transaction, and record completion in `rdioScannerMeta`.
  - Any missing bootstrap indexes are built with `CREATE INDEX CONCURRENTLY` in the background after the server is ready so startup is not blocked on large `calls` tables.
  - Clearer fatal message when migration fails with `SQLSTATE 57P01` (connection terminated mid-migration).

---

## Version 26.06.14 - Released June 10, 2026

### Fixed

- **Server — Startup no longer blocked before workers and HTTP listen**
  - Call processing workers and WebSocket client handling start before delayed-call restore, admin scheduler, and DB maintenance tasks.
  - Delayed-call restore runs in a background goroutine instead of blocking `Controller.Start()`.
  - Log index build and category backfill deferred until after `Controller.Start()` returns and HTTP is about to listen.
  - `logs_timestamp_idx` creation moved out of synchronous migration into post-startup background build.
  - Added `startup:` progress lines to stdout so boot stalls are visible in the console.

---

## Version 26.06.13 - Released June 10, 2026

### Fixed

- **Server — Log category backfill no longer blocks startup**
  - Column migration stays synchronous; index build and row backfill now run after the server is ready in small throttled batches so call ingest and client connections are not starved for DB pool slots during startup.
  - Backfill completion is tracked in `rdioScannerMeta` (fixes repeated full backfill on every restart when the legacy `migrations` table was missing).
  - Progress messages write to stdout only (not re-inserted into the `logs` table during backfill).

- **Server — Automatic PostgreSQL index corruption recovery**
  - Detects B-tree index corruption (`SQLSTATE XX002`) during `WriteCall`, rebuilds the affected index (`REINDEX CONCURRENTLY` with blocking/drop-recreate fallbacks), and retries the insert once so call ingest self-heals without manual DBA intervention.

---

## Version 26.06.12 - Released June 8, 2026

### Added

- **Admin — Admin Assistant (AI copilot)**
  - New **Assistant** tab with OpenAI chat backed by server-side tool calling (`POST /api/admin/copilot/chat`).
  - Reads and changes admin settings with the same data paths as the UI: tags, systems, talkgroups, tone sets, options, users, billing groups, keyword lists, health alerts, logs, calls, Stripe sync, Radio Reference browse/import, and more.
  - Embedded capabilities catalog (`get_admin_config section=capabilities`) documents every read section, read/write action, payload shapes, workflows, and limitations.
  - Confirm-before-write flow: destructive or config changes require explicit admin approval (`confirmed: true`).
  - Tools include log search, health alerts, talkgroup tag audit, tone import parsing, tone history analysis, transcription failure reset, hallucination approve/reject, user invite/transfer, and embedded admin help articles.

- **Admin — Global settings search**
  - Search bar at the top of admin jumps to Config options panels, config sections, Tools, and the Assistant tab via a searchable settings index.

- **Admin — Config sidebar navigation**
  - Config tab uses a left sidebar (User Groups, Users, API Keys, Dirwatch, Downstreams, Systems, Groups, Tags, Keyword Lists, Options, Transcript Parser) instead of a flat tab strip.

- **Admin — Log categories**
  - Server logs are auto-categorized (auth, billing, email, calls, transcription, tones, relay, health, admin, etc.) with regex-based classification and DB migration.
  - Logs tab adds category filter chips, a category column, and category-aware search API (`GET /api/admin/logs/categories`).
  - Standard-library `log` output is captured into the admin logs table alongside structured `LogEvent` entries.

- **Admin — Remote admin access control**
  - **Admin Allowed IPs** option (CIDR or exact IP list) supplements localhost-only access; localhost is always permitted.

- **Admin — OpenAI integration options**
  - Config → Options → Integrations exposes OpenAI API key, base URL, and chat model used by the Assistant and tone/unit auto-learn naming.

### Changed

- **Admin — Visual refresh**
  - Shared dark-theme admin styling (`styles.scss`), updated Config/Logs/System Health/Tools layouts, and cleaner section headers and hints across config editors.

- **Admin — Options editor**
  - Large refactor: collapsible option panels align with the settings search index; improved field grouping for transcription, alerts, email, Stripe, integrations, and audio settings.

- **Admin — Logs tab**
  - Redesigned table with category chips, improved filters, and pagination UX.

- **Admin — System Health tab**
  - Simplified layout and styling aligned with the new admin theme.

- **Admin — Config editors**
  - Dirwatch, keyword lists, systems/talkgroups, tags, groups, API keys, and downstreams updated for sidebar navigation and consistent save/dirty behavior.
  - Removed duplicate legacy `api-keys` component (consolidated into `apikeys`).

- **Server — Radio Reference import**
  - Shared `radioReferenceImportToSystemCore` used by both the HTTP handler and Admin Assistant import action.

### Fixed

- **Admin — Save disabled after config import**
  - Users, user groups, and keyword lists are API-backed shadow arrays in the config form. Invalid imported data (e.g. blank email) silently marked the whole form invalid and disabled Save. Those arrays no longer gate form validity while `getRawValue()` still feeds the full-import save path.

---

## Version 26.06.10 - Released June 7, 2026

### Added

- **Admin — Analyze tone history shows dispatch transcripts**
  - Each suggested tone set now lists the dispatch voice from the calls that produced it, so you can sanity-check what was actually said before adding the set.
  - Transcript selection reuses the live tone-alerting voice attachment: if the tone call carries voice it is used directly; otherwise the next voice call on the talkgroup within the pending-tone window is borrowed (the call the tones would have attached to in real time).

### Changed

- **Server — Auto-learn label uses the post-tone dispatch voice**
  - The OpenAI labeling request now receives the resolved post-tone voice (not the tone-region hallucination) and a stronger prompt: all transcripts belong to one station/unit, so it locks onto the single identifier consistent across them and ignores one-off addresses, patient details, names, and times.

- **Server — Auto-learn frequency tolerance default 10 → 20 Hz**
  - A learned candidate within 20 Hz of an existing tone set is treated as the same set and skipped. Existing saved configs keep their explicit value.

- **Server — Auto-learn minimum A/B separation 90 → 40 Hz**
  - Tight but legitimate two-tone pairs (e.g. 1251.4 / 1184.5 Hz, 66.9 Hz apart) can now be auto-learned. Detection/alerting of already-stored tone sets was never affected by this guard.

- **Admin — Tone set editor cleanup**
  - Removed the unused "Sequence Min Duration" field, moved field descriptors below each input, reduced input height, widened the tone-sets block to full width, and corrected the tolerance hint text.

### Fixed

- **Admin — Unit edit could not be saved**
  - Editing a unit's label/ID now enables Save immediately. Previously the detached edit form only committed (and marked the config dirty) when the row was collapsed, so Save stayed disabled if you edited and saved directly. Edits also commit on paging/search instead of being dropped.

---

## Version 26.06.09 - Released June 8, 2026

### Fixed

- **Admin — Analyze tone history UI**
  - Button no longer stays on “Analyzing…” after the request completes (change detection under OnPush parent).
  - Results render inline under the button instead of a snackbar (stats, partial patterns, suggestion cards).

- **Server — Auto-learn duration windows**
  - Default A-tone max **1.2 s**, B-tone max **3.3 s** (Lordstown-style paging is ~1.0 s A / ~3.1 s B).
  - Migrates legacy presets (A max 0.9 s, B max 2.5 s or 4.0 s) on server start.

- **Server — Analyze tone history lookback**
  - Starts at **7 days / 200 calls per batch**, then expands automatically (14 → 28 → 30 days, up to 2000 calls) when no patterns qualify or partial patterns need more matching calls.
  - Response includes `lookbackHours` so the UI shows how far back was searched.

### Added

- **Server — `import-lfd-calls` dev tool**
  - Imports prod-export MP3s into local Postgres for tone-debug (`server/cmd/import-lfd-calls`).

- **Server — Regression tests**
  - Auto-learn config migration, LFD DB discover, tone history expand logic.

---

## Version 26.06.08 - Released June 7, 2026

### Fixed

- **Server — Tone detection on paging audio (tone-then-voice)**
  - Shared decode path: bandpass without `dynaudnorm` for auto-learn `Discover`; production `Detect` also runs the deployed dynaudnorm chain and merges results so quiet lead-in tones are not lost when dispatch voice follows on the same clip.
  - FFT analysis uses a **20 s** window (stacked pages) and a **3 s** peak reference for silence gating so later voice does not raise the noise floor and hide paging tones at the start.
  - Auto-learn keeps looser `Discover` thresholds (0.4 s min tone, include unmatched frequencies); production `Detect` still requires a match to configured tone-set frequencies.

- **Server — Pending tone stacking**
  - When multiple tone-only calls queue before a voice dispatch, merged pending tones keep the **most recent tone page** as the primary attach label (voice calls inherit the closest preceding page).

- **Server — Tone auto-learn pairing**
  - Default A-tone duration window **0.5–1.2 s**, B-tone **1.5–4.0 s**; pairs earliest valid A with the longest following B per call.

### Added

- **Server — Analyze tone history diagnostics**
  - History analyze logs per-call tone discovery details and includes partial patterns in the API response for admin review.

- **Server — Regression tests**
  - Production export tests for 78 FD DISP (direct `Detect` vs stored tone frequencies) and LFD sample audio (Discover + learned A/B detect).

---

## Version 26.06.07 - Released June 7, 2026

### Added

- **Admin — Analyze call history (talkgroup)**
  - **Analyze tone history** scans recent calls on the channel (default: last 7 days, up to 200 calls), runs FFT tone discovery, and groups patterns by frequency signature.
  - Only returns patterns seen on at least **3 different calls** — same threshold as live auto-learn (`autoLearnToneSetConfig.callsRequired`).
  - OpenAI suggests department/station labels from transcripts; each qualifying pattern is listed with its own **Add tone set** button (save config to persist).
  - Skips stacked-tone calls and patterns that already match configured tone sets on the channel.

### Fixed

- **Server — Tone auto-learn at ingest on paging audio**
  - Auto-learn now runs on **every ingested call** using raw audio when the talkgroup has auto-learn enabled — not only after transcription on voiced calls.
  - Works when **no tone sets are configured yet** (production tone matching still requires configured sets; auto-learn uses FFT `Discover` independently).
  - Logs when zero tones are found in a call; post-transcription pass updates the transcript on the same `callId` candidate record.

---

## Version 26.06.06 - Released June 7, 2026

### Fixed

- **Server — Auto-learn runs per talkgroup without system master toggle**
  - Tone and unit alias auto-learn only required the talkgroup flag at runtime; the system master toggle incorrectly blocked individually enabled channels (e.g. one dispatch TG on a system with bulk rollout off).
  - System-level auto-learn is now **bulk tag rollout only** — turning it off no longer clears talkgroup flags that were enabled individually or via a prior rollout.

---

## Version 26.06.05 - Released June 6, 2026

### Fixed

- **Server — Auto-learn no longer emails per unit ID or tone pattern**
  - Review emails with MP3 attachments were sent for every ambiguous unit alias or stacked tone candidate. Removed — confident matches still auto-add; skipped cases are logged only.
  - Admin UI copy updated to match (logged only, not emailed).

---

## Version 26.06.04 - Released June 6, 2026

### Added

- **Server — Auto-learn tone sets**
  - System and talkgroup toggles observe paging audio on selected channels and build tone-set candidates after enough matching calls (`autoLearnToneSetConfig.callsRequired`).
  - Single-tone patterns with consistent frequencies are auto-added; stacked / ambiguous patterns were emailed to system admins for manual review (removed in 26.06.05 — logged only).
  - **Tag rollout**: enable auto-learn on all talkgroups matching selected tags; optional **auto-off** timer disables rollout on the system and tagged talkgroups when it expires.
  - OpenAI (when configured) suggests human-readable tone-set labels from observed frequencies and transcripts.

- **Server — Auto-learn unit aliases**
  - Maps radio `unitRef` values to human labels (e.g. `45012` → `Engine Five`) using P25 radio metadata and voice transcripts.
  - Consistent P25 alias on every call auto-adds without OpenAI; conflicting aliases or missing metadata trigger an OpenAI naming pass; uncertain results were emailed to system admins (removed in 26.06.05 — logged only).
  - System/talkgroup toggles, tag rollout, and optional auto-off mirror auto-learn tone sets.
  - Reuses `autoLearnToneSetConfig.callsRequired` for the observation threshold.

- **Server — Bulk tone detection rollout**
  - System-level toggle applies production `toneDetectionEnabled` to all talkgroups matching selected tags — useful for enabling tone matching across paging dispatch channels in one step.
  - Stays on until bulk rollout is turned off manually (auto-off timer removed).

- **Admin — OpenAI integration (External Integrations)**
  - Server-wide OpenAI API key and base URL for TLR-powered features (tone auto-learn naming, unit alias auto-learn) — separate from speech-to-text transcription.
  - Selectable chat model (`gpt-5.4-mini`, `gpt-4o-mini`, `gpt-4o`) with per-request cost estimate in the admin UI.

- **Talkgroup — Alerting talkgroup**
  - Per-talkgroup toggle for dedicated dispatch/page channels: queues transcription when users have alerts enabled (no tone/keyword prefs required), bypasses min call duration, skips tone and keyword matching, and fires **transcript** alerts on voiced calls (with deduplication and alert cooldown).

### Fixed

- **Client — White flash / strip below tab content when switching tabs** ([#213](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/213))
  - Angular Material’s light theme paints tab scroll areas white; short tab content left a white band and a brief flash on tab changes.
  - Console board tabs and global Material tab bodies now use the dark board surface (`--tlr-board-surface`).

- **Admin — Hallucination Removal Patterns could not be saved** ([#212](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/212))
  - Form stored patterns as a newline string but the textarea getter/setter treated them as an array; saved values did not display and edits did not mark the form dirty.
  - Bound the field with `formControlName` like other transcription options.

- **Client — Transcripts tab no longer resets filters on every new alert**
  - Auto-refresh is deferred when filters, pagination, or an in-progress training edit are active; a **“New transcripts are available”** banner lets admins refresh when ready.

- **Server — Approve & Send updates the displayed transcript**
  - After approving for training, the call’s `transcript` column is updated to the reviewed text (uppercase) so the Transcripts tab shows the training version locally, not just the original STT output.

- **Server — Auto-learn tone sets now queue transcription**
  - Paging talkgroups with auto-learn enabled (but no user alert prefs) were never transcribed, so pattern discovery could not run. Added `auto_learn_tone_sets` and `auto_learn_unit_aliases` transcription reasons with min-duration bypass.

- **Client — `transcript` alert type in legacy scanner UI**
  - Alerting-talkgroup transcript alerts now display correctly in the classic/legacy main view (type union and label).

- **Admin — System settings layout / text overflow**
  - Long toggle descriptions (auto-learn, auto-populate units, transcription prompt hints) no longer squash beside switches; hints wrap below toggles and wide fields span the full grid.

- **Client — App Font applies to scanner only, not admin**
  - Settings → Display → App Font now scopes custom typography to the scanner shell; admin UI stays on Roboto/Material defaults so configuration pages remain readable.

- **Admin — TLR logo in header**
  - Replaced the generic `radio` icon with the ThinLine Radio logo in the server administration header.

---

## Version 26.06.03 - Released June 1, 2026

### Fixed

- **Server — Request API Key failed with 500 on production servers**
  - `Options.WriteKey` used unsafe SQL string interpolation when saving `transcriptionConfig` after collector registration.
  - Transcription settings containing apostrophes (Whisper prompts, keyterms, etc.) caused the database update to fail even when the collector returned a valid API key.
  - Now uses parameterized queries (`$1`, `$2`) like the rest of options persistence.

---

## Version 26.06.02 - Released June 1, 2026

### Added

- **Transcript Collector — community Whisper training dataset (data collection)**
  - New standalone service (`transcript-collector/`) for reviewed dispatch audio + transcripts from ThinLine Radio servers.
  - Ingest API (`POST /api/v1/submissions`): API-key auth, multipart audio + metadata; **ffmpeg** converts uploads to **16 kHz mono WAV**; writes `data/training/audio/`, matching `.txt` transcripts, and appends **OpenAI/HuggingFace-compatible** `manifest.jsonl`.
  - Stores reviewed and original transcript text in **lowercase**; rejects duplicate submissions for the same TLR call ID per server.
  - Tracks **audio duration** (hours/minutes/seconds) globally and per TLR server; admin portal with submissions list, **Servers** tab, training-audio totals, and **Rebuild manifest** from the database.
  - Self-registration and admin API-key issuance; production URL: `https://transcripts.thinlineds.com`.

- **Client — Transcripts tab: review and send for training**
  - System admins can **Edit for Training**, save drafts, and **Approve & Send** to the transcript collector (audio playback in-panel).
  - **Request API Key** registers this TLR server with the collector (no manual URL/key fields in Admin → Options).
  - **Connected** status, per-server contribution stats, and a **community 5,000-hour** progress bar (all signed-in users on the Transcripts tab).
  - **Already submitted** calls show a badge and cannot be edited or re-sent; collapsible **Training tips** at the top of the tab (formatting, digits, homophones, etc.).

- **Server — transcript review and collector integration**
  - Admin API: collector key request/status, approve/send, per-server stats proxy, draft save with `trainingReviewStatus`.
  - `GET /api/transcripts/training-progress` — global collector training progress for authenticated users.
  - Transcripts list includes `trainingReviewStatus` and `reviewedTranscript`; approve blocked after submit.

---

## Version 26.06.01 - Released June 1, 2026

### Fixed

- **Server — One pager alert per call when multiple tone/keyword triggers match**
  - Users subscribed to several tone sets or keyword triggers for the same call no longer receive multiple Android CallKit / Telecom or iOS pager-style alerts for that call.
  - Regular push notifications still fire for each matching trigger; only the pager-style alert is deduplicated per user+call.

- **Server — Talkgroup alert cooldown respected on all push paths** ([#205](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/205))
  - Pre-alerts, tone alerts, and keyword pushes now honor `alertCooldownSeconds` on the configured talkgroup.
  - Cooldown tracks the tone-source talkgroup on linked-voice setups (not just the voice talkgroup ID).
  - Pre-alert and full tone alert use separate cooldown timers so a pre-alert followed by voice still sends both; a second double-page within the window is suppressed.
  - Duplicate `TriggerToneAlerts` dispatches for the same call (tone detection vs transcription race) are deduplicated.

- **Client — App Font setting applies everywhere** ([#211](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/211))
  - Settings → Display → App Font now updates the entire scanner UI, including Material components, CDK overlays (dropdowns, dialogs, snackbars), and call history (Source column no longer stuck on a separate display font).
  - Font loads at app bootstrap via `AppFontService`; Material typography uses the `--tlr-font-primary` CSS variable at runtime.

---

## Version 26.05.009 - Released May 28, 2026

### Added

- **Server — Cloudflare Workers AI transcription** *(contribution by [@robertlynch3](https://github.com/robertlynch3))*
  - New transcription provider option: **Cloudflare Workers AI** (Whisper models via REST API).
  - Admin options: Account ID, API token, and model ID (e.g. `@cf/openai/whisper-large-v3-turbo`).
  - Server sends call audio to `https://api.cloudflare.com/client/v4/accounts/{id}/ai/run/{model}` and processes the transcript through the existing keyword/tone alert pipeline.
  - Files: `server/transcription_cloudflare.go`, `server/transcription_queue.go`, `server/options.go`, admin transcription options UI.

- **Admin — Cloudflare Workers AI setup guide**
  - In-app panel when Cloudflare is selected: dashboard links, Account ID / API token / model steps, billing note, and link to the REST API docs.
  - Global admin search includes Cloudflare-related keywords.

### Fixed

- **Admin — Tools > Import Units had no effect after Save** ([#206](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/206))
  - Imported unit IDs were merged into a separate config copy but never synced into `originalConfig`; Save always restored units from the pre-import snapshot (empty or stale).
  - `reset()` now merges lazy-loaded units (and talkgroups/groups/tags from Import Talkgroups) into `originalConfig` before Save.
  - First import on a system with no existing units no longer silently fails (`undefined.concat`).

- **Admin — Cleanup Unused Groups / Tags deleted every group or tag** ([#209](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/209))
  - Cleanup scanned the lazy-loaded systems form (empty talkgroups) instead of `originalConfig`, so every group/tag appeared unused and was removed on Save.

- **Admin — Import Units step 3 label**
  - Corrected “review talkgroups to import” → “review units to import”.

---

## Version 26.05.008 - Released May 27, 2026

- UI updates and bug fixes.

---

## Version 26.05.007 - Released May 21, 2026

### Fixed

- **Server — expire pending tones after orphan alert**
  - When stacked tones sit without voice for 60 seconds, the orphan path fires tone alerts and now **clears** the pending stack (`:next` slot, cross-talkgroup watch entries, and waiting short-call timers). Late voice on the same talkgroup can no longer attach tone sets that already alerted as “no voice,” which previously caused false multi-department merges (e.g. Weathersfield orphan + Girard voice).

---

## Version 26.05.006 - Released May 17, 2026

### Added

- **Server — Read-only Health API endpoints (admin-password auth)**
  - New `GET /api/health` — full JSON payload with service identity, uptime, listener/call activity, transcription queue depth, Go runtime stats (goroutines, heap, OS-allocated memory, CPU%), DB pool stats + ping, free-disk on the data dir, and integration status booleans (Central Management paired, relay configured, Hydra enabled).
  - New `GET /api/health/live` — minimal `{"status":"ok"}` for uptime probes.
  - New `GET /api/health/ready` — returns `200 ok` or `503 degraded` with a `reasons[]` list (e.g. `db: ping failed`, `disk: <5% free on data directory`) so orchestrators can pull the scanner from a load-balancer pool when it's unhealthy.
  - All three endpoints are gated by **HTTP Basic Auth using the admin password** (same scheme as `/calls`). No new keys to manage, no admin-UI surface added.
  - Response cached in memory for ~3 seconds so a hostile scraper can't force a `runtime.ReadMemStats` / `db.Ping` per request.
  - No secrets are exposed in any payload — relay/CM URLs and external API keys are reduced to booleans (`relay_configured`, `hydra_api_key_present`, etc.).

### Internal

- Captured `processStartTime` at the top of `main()` for accurate `uptime_seconds`.
- New `HealthService` (`server/health.go`) wired onto `Controller.Health`; reuses the same `gopsutil` process sampler approach used by the Central Management heartbeat so health calls don't reset the heartbeat's CPU window.

---

## Version 26.05.005 - Released May 17, 2026

### Fixed

- **Server — Tone alerts: short dispatch transcripts no longer blocked by 8-word voice rule**
  - Pending-tone attach and tone DB alerts now use `isVoiceForToneAlerts`, which accepts meaningful short dispatch (e.g. station names and box numbers) while still rejecting tone-only text (`BEEP`, repeating characters).
  - **Keyword alerts** and other paths continue to use the stricter `isActualVoice` (minimum 8 words).
  - Example: call 39912391 (May 17, 2026) had a valid 6-word transcript but was classified as tone-only; orphan alert showed “no voice call available” despite voice on the recording.

- **Server — CORS on public registration endpoints**
  - `/api/public-registration-info` and `/api/public-registration-channels` now allow browser requests from the ThinLine Radio website and other origins (for public scanner directory pricing).

- **Client — Unit label display**
  - Search and main views use shared unit formatting so labels display consistently.

---

## Version 26.05.004 - Released May 15, 2026

### Fixed

- **Server — Tone detection, stacked pending tones, and orphan alerts (`callId = 0`)**
  - **First known report:** This is the first production incident of this failure mode we are aware of (investigated May 15, 2026 on system ref 78, talkgroup ref 46036 / 78 FD DISP). It is now fixed.
  - **Root cause:** Tone detection ran asynchronously on a copy of the call **before** `WriteCall` assigned a database `callId`. All downstream steps used `callId = 0`, so tone results never persisted on the real call rows and the 60-second orphan safety net could not load the call to create alerts.

- **Example failure (May 15, 2026 — stacked tone page, no voice on dispatch)**

  Multiple short clips on one channel within ~20 seconds; detection and pre-alerts worked, but **no rows** were written to the `alerts` table and `hasTones` stayed `false` on every call:

  | Call time (ET) | callId   | Detected / matched        | Pre-alerts | DB `alerts` row |
  |----------------|----------|---------------------------|------------|-----------------|
  | 05:03:29       | 39395685 | Champion Duty (376 + 1055 Hz) | 13 users   | None            |
  | 05:03:34       | 39395698 | Weathersfield 42            | 18 users   | None            |
  | 05:03:40       | 39395709 | Howland Duty                | 16 users   | None            |
  | 05:03:45       | 39395718 | Newton Falls Duty           | 13 users   | None            |

  Logs showed detection under the wrong id, for example:

  ```text
  tone detection starting for call 0 (talkgroup=46036, audioSize=29620 bytes)
  tones detected for call 0: 376.1 Hz, 1054.7 Hz
  tone set(s) matched for call 0: Champion Duty
  storing as pending for talkgroup 46036
  transcription completed for call 39395685: no voice detected (tone-only), no alert created
  ```

  Sixty seconds after the **first** pending store, the orphan path ran but could not load call `0`:

  ```text
  orphaned tones detected after 60 seconds for call 0 - triggering alert without voice
  failed to load orphaned tone call 0: calls.getcall: cannot retrieve system id 0 for call id 0
  ```

  By contrast, an earlier page on the same talkgroup at **04:56** attached pending tones to a **voice** call and created alert `321581` (Newton Falls Off Duty on call 39395092) — the same pipeline works when `callId` and voice dispatch align.

- **Fixes in this release**
  - Run tone detection **after** `WriteCall` so logs, `updateCallToneSequence`, `storePendingTones`, and orphan timers use the real `callId` (with a short wait/sync guard in the async worker).
  - Orphan handler loads the call via `pending.CallId` when the timer argument is stale, writes the merged `toneSequence` to the database, then triggers `TriggerToneAlerts`.
  - **Stacked pending:** Each time a new matched tone set is merged into the active pending stack, the stack anchor (`CallId` + call timestamp) moves to the **latest** clip and the **60-second orphan timer resets**; older timer goroutines exit when the anchor timestamp advances. When voice transcription arrives on the talkgroup, all merged tone sets attach to that call, alerts fire, and pending is cleared (unchanged intent, now reliable with valid ids).
  - Expired-pending replace path schedules an orphan check (was missing).
  - Clearer log line when a clip is tone-only but has matched tone sets in the database (pending until voice or orphan).
  - Files modified: `server/controller.go`, `server/transcription_queue.go`, `server/tone_detection_test.go` (new)

---

## Version 26.05.003 - Released May 10, 2026

### Changed

- **General UI** — styling and layout updates across the main listener experience, search, select, alerts, settings, and related panels
- **Admin — Push notification / relay API key** — In-app guidance that requesting or changing a relay API key requires a supported browser context (HTTPS, or http://localhost / http://127.0.0.1), and that the server listen address should include **0.0.0.0** when using localhost, to avoid “Failed to initialize authorization” when opening admin as plain http on a LAN IP only

### Fixed

- **General bug fixes** — server and client correctness and stability improvements (including API, call handling, scan lists, and client services)

---

## Version 26.05.001 - Released May 4, 2026

### New Features

- **Mobile app — Add scanners with listener account email**
  - Scanner Management: “Add scanners with account email” opens a two-step flow: enter listener email to see which servers have that account, then enter password to fetch PINs and add scanners (no email magic link required)
  - Uses the relay `POST /api/mobile-app/listener-scanners` endpoint: **email-only** body returns server names/URLs; **email + password** returns PINs as before

- **Relay server — Listener directory on the same path as PIN lookup**
  - `POST /api/mobile-app/listener-scanners` with JSON `{"email"}` only (omit password) returns the same server list the dedicated directory handler would, so reverse proxies that only allow this path still support the new mobile flow
  - `POST /api/mobile-app/listener-scanner-directory` remains available for direct use

- **Scanner server — Relay listener email directory for mobile sign-in**
  - On first successful startup after upgrade, POSTs the full set of listener account emails to the relay (`/api/scanner-listener-emails`); subsequent add/remove/email-change sends deltas (`/api/scanner-listener-emails/delta`)
  - Relay exposes `POST /api/webhook/relay-listener-pin` so the app can obtain PINs when signing in with email + password (per scanner)

### Changed

- **Relay server — Windows build output**
  - `make windows`, `build-windows.sh`, `build-windows.bat`, and `package-windows.sh` now place the Windows executable at **`dist/relay-server.exe`** (Linux/macOS artifacts stay under `build/`); `BUILD.md` updated accordingly

- **Mobile app — Relay errors**
  - Clearer messages for non-2xx responses, timeouts, and connection failures when talking to the account service host

### Fixed

- **Scanner server — Relay listener email initial sync**
  - One-time database migration **`20260504000000-relay-listener-emails-resync`** clears `relayListenerEmailsInitialSyncDone` so the scanner performs a full listener-email replace on the next startup (covers upgrades where the flag was set before emails were present on the relay or the first POST failed)
  - Startup logs when relay URL/API key is missing, when the full list POST runs (with email count), when the POST fails (retry next restart), and when the initial sync completes

---

## Version 26.04.038 - Released Apr 22, 2026

### New Features

- **Server — Per-system “Auto-populate units”**
  - New `systems.autoPopulateUnits` column (migration default `false`): when enabled, unit ID and non-empty label from incoming call metadata are merged into that system’s unit list
  - Operates independently of talkgroup/system auto-populate; default off so unit lists are not modified unless an admin opts in
  - `call.Units` is still derived from `Meta.UnitRefs` when empty for normal call handling and client emit

- **Admin — System settings toggle**
  - “Auto-populate units” slide toggle on each system’s settings panel with a short hint describing behaviour

---

## Version 26.04.037 - Released Apr 15, 2026

### Changed

- **Server — Arrival-time-only duplicate detection**
  - Duplicate detection now uses server arrival time (`receivedAt`) exclusively — PCM content hash and P25 radio timestamp checks have been removed
  - Two-pass approach: in-memory cache check first (catches simultaneous uploads before either is written to the database), then database check (catches near-simultaneous uploads within 1 second)
  - Duplicate calls are dropped immediately — no database write, no downstream delivery, no transcription, no tone detection

- **Server — Downstream forwarding loop prevention**
  - Calls forwarded to a downstream TLR server are tagged with a `tlrForwarded=1` form field in the multipart upload
  - Receiving servers honour this tag: the call is saved and emitted to local clients but is never re-forwarded, preventing circular call loops between two servers that downstream to each other
  - The forwarded tag travels in the call's form data (not an HTTP header) so it survives proxy forwarding

- **Server — Background purge of legacy duplicate rows on startup**
  - Any `isDuplicate = true` rows left in the database from before duplicates were dropped at ingest are deleted in small batches (100 rows, 250 ms pause) by a background goroutine at startup

---

## Version 26.04.036 - Released Apr 17, 2026

### Changed

- **Admin — Transcript Parser configuration loads with the main config**
  - Hydrates from `options.transcriptParserConfig` already returned on the initial admin load instead of a separate `GET /api/admin/transcript-parser`, so the panel opens immediately like other configuration sections

### Fixed

- **Server — Interactive setup wizard on Windows (and when `psql` is not on PATH)**
  - Choosing local database setup (`1`) no longer exits the process with `Setup failed: PostgreSQL not installed` when only the `psql` CLI is missing; the wizard uses the Go driver and does not require `psql`
  - Clearer choice text between local wizard (create DB/user) vs remote credentials; Windows-specific PATH guidance
  - Password prompts use `os.Stdin` for `term.ReadPassword` (correct console handle)

---

## Version 26.04.035 - Released Apr 15, 2026

### New Features

- **Configurable transcript parser with unit and dispatch-channel annotations** — contributed by [Carter (@Carter121)](https://github.com/Carter121) ([#181](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/pull/181))
  - **Server:** `TranscriptConfig` (word lists, aliases, corrections, reject list), fuzzy matching (Levenshtein), `AnnotateTranscript` with corrections and canonical substitutions, Unicode rune offsets for clients; `GET`/`PUT` `/api/admin/transcript-parser`; `transcriptAnnotations` on call, alert, and transcript API payloads
  - **Admin:** Transcript Parser configuration screen (lists, aliases, inline docs)
  - **Client:** shared `transcript-utils` / `renderAnnotatedTranscript()`; highlighted spans for units and dispatch channels in now-playing, call detail, alerts, and transcripts views

---

## Version 26.04.034 - Released Apr 15, 2026

### Changed

- **Server — Duplicate calls are now silently dropped at ingest**
  - Previously, duplicate calls were written to the database with `isDuplicate = true` and still processed by most of the pipeline
  - Duplicates are now dropped immediately after detection — no database write, no downstream delivery, no transcription, no tone detection
  - This prevents circular duplicate call loops that could occur between two downstream servers when duplicates were still being forwarded

- **Server — Background purge of legacy duplicate rows**
  - On startup, a background goroutine deletes all existing `isDuplicate = true` rows from the database in small batches (100 rows at a time with a 250 ms pause between batches) to avoid long table locks
  - Progress is logged when complete (e.g. `purgeLegacyDuplicates: removed N legacy duplicate rows`)

---

## Version 26.04.033 - PULLED

> **This release was pulled.** The changes introduced in 26.04.033 caused circular duplicate call loops between two downstream servers. Reverted to 26.04.032 baseline; fixes carried forward into 26.04.034.

---

## Version 26.04.032 - Released Apr 14, 2026

### New Features

- **Server — Tone set CSV import**
  - Optional columns for **A/B/Long max duration** (`AToneMaxDuration`, `BToneMaxDuration`, `LongToneMaxDuration`, plus common aliases) map to the same fields as the admin talkgroup form
  - Optional **sequence minimum duration** (`SequenceMinDuration`, `SequencesMinDuration`, `TonePatternMinDuration`, `ToneSetMinDuration`); when omitted, overall sequence min is still derived from per-tone minimums as before

### Changed

- **Documentation — Tone detection sample CSV**
  - `docs/examples/tone-detection-sample.csv` now includes max-duration and sequence-min columns and an example row with B-tone max only

### Fixed

- **Server — Panic log formatting in `HandleCall`**
  - `SiteRef` / `Meta.SiteRef` are strings; panic recovery logging used `%d`, which broke `go build`

---

## Version 26.04.031 - Released Apr 14, 2026

### Fixed

- **Server — Radio Reference TRS site list parsing**
  - Site list XML nests `<item>` under `<siteFreqs>` and `<siteLicenses>` as well as under `<return>`; the parser previously matched every `//item`, treating thousands of frequency/license rows as sites and logging spurious “No siteFreqs” lines
  - Parser now selects only site rows with `//item[siteNumber]`, matching Radio Reference’s structure and avoiding heavy work that could time out or fail imports on large systems

- **Admin — Delete correct Sites and Units row**
  - Sites and Units tables use sorted `FormArray` data; delete used the visible row index or `indexOf()` on the sorted list, which removed the wrong `FormArray` control (especially visible with duplicate unit IDs)
  - Delete now resolves the row’s `FormGroup` in the underlying `FormArray` by reference, consistent with talkgroup removal

- **Server — Duplicate `units` rows and wrong `unitId` / `unitRef` round-trip**
  - `MarshalJSON` had exposed radio `unitRef` as JSON `"id"` while `FromMap` treated `"id"` as the database primary key, so saves could insert bogus `unitId` values and duplicate `(systemId, unitRef)` rows
  - JSON now uses `"id"` for the real `unitId` and `"unitRef"` for the radio ID; `FromMap` detects legacy payloads where both fields were the same
  - `Units.WriteTx` updates existing rows by `(systemId, unitRef)` when the client has no valid PK match, avoids inserting with a mistaken client `unitId`, and tightens orphan deletion (incoming primary keys plus in-use refs for rows without a PK yet)

- **Docker — Fresh install `.env` and Compose**
  - `docker-deploy.sh` wrote `.env` at the repository root but opened `docker/.env` in the editor; Compose loads `.env` next to `docker-compose.yml`, so `DB_PASS` was missing and services failed to start
  - `.env` is now created and edited under `docker/`; optional one-time copy from a legacy root `.env`; validation for empty `DB_PASS`; root `docker-deploy.sh` wrapper delegates to `docker/docker-deploy.sh`
  - `env.docker.example` uses `DATA_PATH=./data` relative to `docker/`; README / `docker/README.md` / `docker/DOCKER.md` quick starts updated for current paths

### Changed

- **Server — AssemblyAI transcription request**
  - Replaced deprecated `word_boost` with `keyterms_prompt` for all speech models (AssemblyAI will reject `word_boost` after May 11, 2026); admin copy under Options → Transcription describes keyterms

---

## Version 26.04.030 - Released Apr 10, 2026

### New Features

- **iOS — Pager-style alerts via CallKit incoming call**
  - Pager alerts now show as incoming phone calls via CallKit with custom ringtone
  - User answers to hear dispatch audio, call auto-ends when audio finishes
  - Custom ringtone picker in App Settings (all bundled alert sounds available)
  - When app is in foreground, CallKit is skipped — no call UI interruption
  - Dispatch audio only plays after answering, not while ringing

- **Android — Pager-style alerts via Telecom ConnectionService**
  - Incoming call UI with full-screen activity (works on lock screen)
  - ThinLine Radio logo on the incoming call screen
  - Answer/Decline buttons, custom ringtone plays while ringing
  - Dispatch audio plays through speaker at full volume (USAGE_ALARM)
  - Auto-answer setting in App Settings (plays audio immediately without call UI)
  - Power/volume button silences ringtone

- **Per-device live feed tracking**
  - Mobile app sends FCM token over WebSocket after authentication (new `FCM` command)
  - Server links WebSocket sessions to push tokens for per-device state tracking
  - VoIP pushes (iOS) and pager flag (Android) are skipped when that device has live feed active
  - Web client sessions do not affect mobile pager alerts

- **Per-device disconnect notifications**
  - Disconnect push only sent to the specific device that disconnected
  - Web clients no longer trigger disconnect notifications to mobile devices
  - Requires the updated mobile app to send the `FCM` WebSocket command

- **Pager alert ringtone picker** (both platforms)
  - New setting in App Settings under Notification Sounds
  - Choose from all bundled alert sounds (Alert, Chirp Long, Classic, Smoke Alarm, etc.)
  - Preview plays when selecting a sound
  - iOS: updates CallKit ringtone immediately, Android: plays via MediaPlayer

### Fixed

- **Server — Pre-alerts excluded from VoIP/pager**
  - Tone-detected pre-alerts (waiting for voice) no longer trigger incoming call UI
  - Only full dispatch calls with audio trigger pager-style alerts

- **Server — FCM notification sound suppressed for iOS pager alerts**
  - When pager is enabled, FCM notification sound is set to empty so only CallKit ringtone plays
  - Prevents double audio (notification sound + CallKit ringtone) simultaneously

- **iOS — Live feed audio resumes after pager call ends**
  - Audio session is reactivated after CallKit deactivates it
  - Flutter audio service notified to resume playback

### Server Changes (backward compatible)

- New `FCM` WebSocket command (optional — old apps ignore it, server works as before)
- `IsDeviceLiveFeedActive()` and `IsUserLiveFeedActive()` helpers on Clients
- `sendDisconnectPushNotificationToDevice()` for per-device disconnect
- Test pager alert endpoint re-added for development (remove before production release)

---

## Version 26.04.027 - Released Apr 9, 2026

### Fixed

- **Server — ffprobe returning incorrect audio duration for SDR Trunk M4A files**
  - ffprobe was reading duration from the container header (`format=duration`) which for SDR Trunk M4A files contains a pre-allocated placeholder rather than the actual recording length, causing durations like `1.008s` to be stored for calls that were actually `6s`
  - ffprobe now reads both stream-level duration (`stream=duration`, derived from actual audio frames) and format-level duration, preferring stream duration when available
  - This affects all files where conversion is disabled — converted files were already unaffected as re-encoding rebuilds the container with the correct duration

---

## Version 26.04.026 - Released Apr 9, 2026

### Fixed

- **Admin — Support email field restored in Options → Branding**
  - The "Support Email" input was accidentally dropped from the admin UI during the admin page overhaul ([#160](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/160))
  - The underlying `email` option was fully preserved in the database and backend throughout — only the HTML input element was missing
  - Admins can now set a support contact address under **Options → Branding → Support Email**
  - When set, the login page displays a "Contact Support" mailto link; when blank, the existing "no email support" message is shown

---

## Version 26.04.025 - Released Apr 8, 2026

### Security

- **Server — Removed open test-pager-alert endpoint**
  - `POST /api/admin/test-pager-alert` was unauthenticated and publicly accessible — any caller could trigger push notifications to any user
  - The route and handler have been removed entirely

---

## Version 26.04.024 - Released Apr 8, 2026

### Fixed

- **Server — Pager alert audio fetch failing with 400 (scientific-notation `callId` in URL)**
  - `callId`, `systemId`, and `talkgroupId` were placed into the FCM data payload as raw integers
  - Go's JSON decoder parses all JSON numbers into `float64` when unmarshalling into `interface{}`, so the relay server converted `29874435` to `float64(29874435)` and then formatted it with `%v`, producing `"2.9874435e+07"`
  - The mobile app built the audio URL as `/api/calls/2.9874435e+07/audio`, which the server rejected with HTTP 400
  - All three IDs are now serialised to strings with `fmt.Sprintf("%d", ...)` before being placed in the payload — the relay no longer touches them as numbers

---

## Version 26.04.023 - Released Apr 9, 2026

### Changed

- **Server — Duplicate timestamp match window is now configurable via the admin UI**
  - The ±millisecond window used to compare call timestamps when detecting duplicates was previously hardcoded at 800 ms
  - Admins can now adjust this under Options → **Timestamp Match Window** (default: 800 ms, range: 100–30,000 ms)
  - Increasing this value (e.g. to 1200 ms) catches simulcast uploads from recorders whose clocks differ by up to 1 second
  - The existing "Detection Timeframe" field has been renamed to **Cache Retention** with a corrected description — it controls how long call fingerprints are held in memory, not the comparison window

---

## Version 26.04.022 - Released Apr 9, 2026

> ⚠️ **DUPLICATE DETECTION CHANGE — READ BEFORE DEPLOYING**
>
> Timestamp-based duplicate detection has been **replaced with PCM audio content hashing**.
> If you experience missed or incorrectly flagged duplicate calls after upgrading, **roll back to 26.04.021** — rollback is safe; the database schema is forward-compatible and no data will be lost.
> Timestamp-based matching will be re-introduced if issues are reported. This version was validated against 12+ hours of continuous live traffic with zero false positives or false negatives observed.

### Changed

- **Server — Duplicate call detection overhauled (timestamp matching replaced with audio content hashing)**
  - Duplicate detection now uses PCM content hashing (SHA-256 of raw decoded audio) as the primary method — two calls are only flagged as duplicates when their actual audio is byte-for-byte identical after decoding, regardless of container format or codec
  - Timestamp-based matching has been removed as the primary detection mechanism; it was producing false positives on systems that assign coarse wall-clock timestamps (e.g. SDR Trunk) where two distinct calls could share the same second-level timestamp
  - All calls — including detected duplicates — are now stored in the database (`isDuplicate = true`) rather than dropped, so all audio is retained for review and debugging
  - Validated against 12+ hours of continuous manual review with zero false positives and zero false negatives observed

- **Server — `/calls` debug page restricted to admin authentication**
  - The call debug page (`/calls`, `/calls/audio/`, `/calls/verify`) was previously unauthenticated and publicly accessible
  - All three routes are now protected by HTTP Basic Auth verified against the admin password — the browser will prompt for credentials on access

- **Server — Audio duration stored in the database now matches browser playback length**
  - Duration is now always derived from the final converted audio rather than the original upload, preventing mismatches caused by pre-allocated duration headers in SDR Trunk M4A files

---

## Version 26.04.021 - Released Apr 9, 2026

### Fixed

- **Server — Batched live alerts had no pager audio (CallKit only on iOS)**
  - `sendBatchedPushNotificationWithToneSet` sent all FCM batches with `pager_alert` omitted; only the separate VoIP batch included it, so PushKit/CallKit fired but the Flutter FCM background handler never ran (it requires `pager_alert` in the FCM data)
  - For users with pager-style playback enabled for the talkgroup, iOS and Android FCM tokens are now bucketed under keys `ios+pager:…` / `android+pager:…` and those batches include `pager_alert: "true"`, matching behaviour of the single-user `sendPushNotification` path

- **Server — Admin `POST /api/admin/test-pager-alert` did not trigger pager playback**
  - The handler called `sendNotificationBatch` with `extraData` always `nil` and grouped devices with a naive `platform == "ios"` check, so `pager_alert` was never set and VoIP tokens were mishandled
  - The test path now mirrors `sendPushNotification`: `resolveUserPagerAlert`, `resolveUserAlertSound`, legacy OneSignal handling, VoIP-only-when-enabled, and `pager_alert` in extras when appropriate

---

## Version 26.04.020 - Released Apr 8, 2026

### Fixed

- **Server — Pager alert VoIP push sent for all calls regardless of user preference**
  - `pager_alert: "true"` was unconditionally added to every call notification payload and VoIP tokens were included for all calls where `call != nil`, meaning every iOS device with a VoIP token received a PushKit/CallKit wake for every call — even talkgroups where the user never enabled pager-style playback
  - `resolveUserPagerAlert()` added: reads from the in-memory `PreferencesCache` (O(1), no DB round-trip) and returns whether the user has pager-style audio enabled for the specific talkgroup, with tone-set-level override support
  - VoIP tokens and the `pager_alert` flag are now only included in the notification payload when `resolveUserPagerAlert()` returns true for that user+talkgroup combination
  - Fix applied to both `sendPushNotification` (single-user path) and `sendBatchedPushNotificationWithToneSet` (multi-user path); VoIP tokens in the batched path are now collected per-user into a separate slice and sent as their own batch with `pager_alert: "true"` only when warranted

- **Server — `resolveUserAlertSound` hitting the database on every notification**
  - `resolveUserAlertSound` was issuing a `SELECT` query per user per call instead of using the in-memory `PreferencesCache`
  - Both `resolveUserAlertSound` and the new `resolveUserPagerAlert` now read from `PreferencesCache.GetPreference()`, consistent with the alert engine, keyword matcher, and tone detector

- **Relay Server — `content-available: 1` set on every iOS FCM message**
  - `content-available: 1` instructs iOS to wake the app silently in the background for every incoming push, including disconnect notifications
  - The background FCM handler was receiving disconnect notifications, triggering a reconnect, and re-enabling the live feed — causing the scanner to start playing audio even when the user had closed the app
  - `content-available: 1` is now only set on iOS FCM messages when `pager_alert == "true"` is present in the data payload; regular alert and disconnect notifications arrive as plain banner notifications only

---

## Version 26.04.019 - Released Apr 7, 2026

### New

- **Mobile — Pager-style alert playback**
  - Per-talkgroup and per-tone-set toggle to enable pager-style audio playback when the app is backgrounded
  - When enabled, the app fetches and plays the call audio natively in the background after the push notification arrives — no app interaction needed
  - Uses a native serial audio queue on both Android (`MediaPlayer` via `SingleThreadExecutor`) and iOS (`AVAudioPlayer` via a serial `DispatchQueue`): multiple simultaneous alerts are queued and played one after another rather than overlapping or cutting each other off
  - Duplicate callId deduplication in the native queue: if tone-alert and keyword-alert fire for the same call at the same time, only one playback is queued

- **Server — Pager-alert preference persistence**
  - `pagerAlert` and `toneSetPagerAlerts` columns added to `userAlertPreferences` (auto-migrated on startup)
  - `GET /api/alerts/preferences` now returns both fields; `PUT /api/alerts/preferences` saves them — toggles now survive app restarts and preference reloads from the server

- **Server — VoIP/PushKit push gating**
  - APNs VoIP pushes are now only sent when the notification is a real pager-alert call (`pager_alert: true` in the payload)
  - Regular test pushes, disconnect alerts, and keyword-only alerts no longer trigger the CallKit UI on iOS
  - Fix applied at both the TLR Scanner Server (excludes VoIP tokens when `call == nil`) and the Relay Server (checks `pager_alert` flag before sending APNs VoIP)

- **Server — Pager-alert test endpoint respects user toggles**
  - Removed the `pager_force` bypass from `TestPagerAlertHandler` — the admin test endpoint now respects each device's per-talkgroup pager-alert setting, consistent with real alert behaviour

---

## Version 26.04.018 - Released Apr 6, 2026

### Fixed

- **Admin — API key / downstream "Choose Systems" dialog shows 0 talkgroups**
  - Systems in the root config form are built with talkgroups skipped for performance (lazy-loaded only when a system is opened)
  - The systems-selection dialog now receives `rawSystems` (the original config data with full talkgroup lists) via the `apikeys` and `downstreams` components
  - When the form's talkgroup array is empty the dialog falls back to the raw data, so all talkgroup counts and checkboxes display correctly without any change to load-time performance
  - `downstreams` component receives the same fix; users and user-groups were already unaffected (they build their own forms or use a separate UI)

- **Server — Auto-populate race condition causes FK violation on `talkgroupGroups`**
  - When two calls arrived simultaneously for the same new talkgroup, a second goroutine could read a group or tag from the in-memory list before its DB-assigned ID was written back, resulting in `groupId = 0` being persisted
  - `talkgroup.WriteTx()` now skips any `groupId == 0` entry in the `GroupIds` slice instead of attempting the `talkgroupGroups` INSERT, eliminating the `SQLSTATE 23503` foreign-key violations
  - `group.Write()` now captures the database-assigned ID immediately after INSERT using `RETURNING "groupId"` (PostgreSQL) or `LastInsertId` (SQLite/other), so the in-memory group pointer carries its real ID before the write lock is released
  - `tag.Write()` receives the same fix (`RETURNING "tagId"` / `LastInsertId`), closing the equivalent race for tags

---

## Version 26.04.017 - Released Apr 5, 2026

### New

- **Admin — Master settings search bar**
  - Added a global search bar above the tab group on the admin panel
  - Searches across all Options panels, all Config sections (Systems, Users, API Keys, Groups, Tags, etc.), and all Tools by label, keywords, and breadcrumb path
  - Clicking a result switches to the correct tab, navigates to the matching section, and auto-opens and scrolls to the relevant Options expansion panel
  - Results capped at 10, shown in a floating dropdown with icon, label, and breadcrumb (e.g. "Config → Options → Email")
  - Press `Escape` or click away to dismiss; `×` button clears the query

- **Admin — Unsaved changes indicator and header save/reset buttons**
  - "Unsaved changes" badge with pulsing red dot appears in the top header when the config form is dirty
  - Save and Reset buttons added to the top header bar, visible only on the Config tab
  - Reset now performs a full `window.location.reload()` to guarantee a clean state without any flicker
  - Buttons and badge are hidden on smaller screens (icon-only mode on mobile)

- **Admin — Options page collapsible sections**
  - All settings panels are collapsed by default and sorted A–Z: Alert & Health Monitoring, Audio Settings, Branding, Email, External Integrations, General Settings, Stripe Payments, Transcription Settings, User Registration
  - `panelsReady` guard with forced `cdr.detectChanges()` prevents the expanded-then-collapsed flicker on initial load and after reset
  - All panel expanded flags are explicitly reset to `false` before hiding so panels never flash open on re-render

- **Admin — Per-system no-audio alert settings in Options**
  - Moved all System Health Alert settings (master toggle, transcription failure alerts, tone detection alerts, no-audio alerts, alert retention) from the System Health page into Options → Alert & Health Monitoring
  - Added per-system no-audio threshold table under Alert & Health Monitoring, allowing per-system enable/disable and custom threshold minutes
  - System Health page now shows only live stats with a banner directing users to Options for configuration

- **Admin — Email verification option for user registration**
  - Added `EmailVerificationRequired` option under User Registration in Options
  - When enabled, signup uses a two-step flow: user enters email → receives 6-digit code → completes registration form
  - Users registering via invitation or access code are automatically marked as verified; no verification email is sent
  - Password reset now works regardless of email verification status
  - New `RequestSignupVerificationHandler` API endpoint sends a 6-digit code email using a dedicated `SendSignupVerificationEmail` method

- **Admin — Reconnection Manager always enabled**
  - Reconnection Manager is now always on server-side
  - Grace period and max buffer size settings remain configurable

- **Server — No-audio monitoring improvements**
  - Per-system no-audio monitoring goroutines now use dedicated stop channels for clean restart/shutdown without goroutine leaks
  - `StartNoAudioMonitoringForAllSystems` stops existing goroutines before spawning new ones
  - Monitoring automatically restarts when options are saved from the admin panel
  - `StartSystemHealthMonitoring` now performs immediate startup checks for transcription failures and tone detection issues in addition to the hourly ticker

### Changed

- **Admin — Options UI reorganisation**
  - Renamed "Security & Access Control" panel to "Audio Settings"; moved audio conversion and duplicate detection settings into it
  - Renamed "Push Notifications & Email" panel to "Email"; updated icon from bell to envelope
  - Moved Stripe Payments and User Registration into their own top-level expansion panels
  - Added Branding as a top-level expansion panel (Branding Label, Base URL, Server Logo, Favicon)
  - Renamed "Email Logo" to "Server Logo"

- **Admin — Search index coverage**
  - Added dedicated entries for Relay Server, Relay Server API Key, and Push Notifications
  - "Push notifications" keyword now maps to the Email panel (where relay server toggle lives)

### Fixed

- **Admin — Options page loading expanded (flicker bug)**
  - Root cause: `panelsReady = false` was set but change detection was not forced immediately, so the `setTimeout(0)` re-showed panels before they had actually hidden
  - Fixed by calling `cdr.detectChanges()` immediately after setting `panelsReady = false`, explicitly collapsing all nine panel flags first, and increasing the reveal delay to 80 ms

- **Admin — Tags and Groups showing "Unused" until talkgroups loaded**
  - Fixed by checking usage against the full `originalConfig` instead of the lazy-loaded FormArray

- **Admin — Chrome/Edge "Save password?" prompt on settings fields**
  - All non-login `type="password"` inputs converted to `type="text" class="masked-pw"` so Chrome's password detector never triggers outside the login form
  - `.masked-pw` class uses `-webkit-text-security: disc` to visually render as bullet characters, identical in appearance to a password field
  - `autocomplete="off"` added to all admin `<form>` elements and all text inputs
  - `autocomplete="new-password"` applied to remaining password-typed inputs (login form excluded)
  - Global `MutationObserver` in `index.html` stamps autocomplete attributes on any inputs Angular renders dynamically after boot
  - `navigator.credentials.preventSilentAccess()` called on page load to opt the admin panel out of the browser credential manager

- **Web Client — Live feed: Now Playing and call history out of sync**
  - Natural end of a transmission used `stop({ emit: false })` during the inter-call delay, so the UI never learned the call had finished until the next call was decoded — finished calls appeared late in “Call history (last hour)” and Now Playing could still show the previous transmission
  - Natural end now emits `stop({ emit: true })` so the finished call moves into history and Now Playing clears as soon as audio ends
  - Inter-call delay before dequeuing the next call reduced from 1000 ms to 350 ms
  - Now Playing “Source” only uses live `callUnit` when it matches a source/tag on the current call; otherwise it falls back to call metadata so a leftover unit ID from the prior transmission cannot display on the new row

### Performance

- **Server — In-memory duplicate call detection cache**
  - Added a mutex-protected in-memory cache that catches duplicate calls before they reach the database, closing the race window where two identical calls arrive simultaneously and both pass the DB check because neither has been written yet
  - Keyed by `systemId + talkgroupId` (bit-shifted composite key), each entry stores the most recent call timestamp; an incoming call is rejected if an entry exists within the configured detection timeframe
  - Background eviction goroutine runs every 30 seconds and removes entries older than 2× the detection timeframe, preventing unbounded memory growth — the map holds at most one entry per active talkgroup
  - Cache is checked before the legacy database query; rejected calls are logged as `"duplicate (legacy/cache)"` to distinguish from DB-level catches (`"duplicate (legacy)"`)
  - Graceful shutdown stops the eviction goroutine; cache is initialized at startup with the configured `duplicateDetectionTimeFrame`

- **Server — RAM caching for high-impact database queries**
  - Implemented in-memory caching for user alert preferences, keyword lists, system/talkgroup ID lookups, and recent alerts (1-hour window)
  - All caches use `sync.RWMutex` for thread-safe concurrent access
  - Composite keys (systemId, talkgroupId) now use bit-shifting for efficient numeric map keys instead of string concatenation
  - Database queries replaced with cache lookups in `alert_engine.go`, `api.go`, `controller.go`, and `transcription_queue.go`
  - Caches automatically reload after database writes to maintain consistency

- **Admin — Lazy loading for talkgroups in Systems configuration**
  - Systems overview page now loads instantly without instantiating thousands of FormControls
  - Talkgroups load progressively in the background when a system is opened, keeping initial paint low
  - Implemented per-system tracking to ensure only loaded systems have talkgroups included in saves
  - Systems that weren't opened retain their original talkgroup data from the backend
  - Optimized FormArray getters to return sorted cached views instead of clearing/repopulating on every access
  - Fixed critical bug where FormArray getters were destroying and recreating thousands of FormControls on every interaction

## Version 26.04.016 - Released Apr 1, 2026

### Fixed

- **Web Client — Now Playing row not always showing active transmission**
  - `event.emit({ call })` was only fired after `decodeAudioData` completed (an async operation), meaning the Now Playing row stayed blank for the entire 1-second inter-call gap plus however long browser audio decoding took
  - Moved the call emit to immediately after the call is dequeued, before decryption and decode begin — Now Playing metadata now appears as soon as the next call is selected, with no visible blank period between transmissions
  - Removed the now-redundant emit inside the `decodeAudioData` error callback

- **Duplicate alerts in web app for the same call**
  - Keyword alert deduplication was checking `callId + keywordsMatched` (exact match), so `["FIRE"]` and `["FIRE","MEDICAL","BREATHING"]` would both insert as separate rows for the same call
  - Changed the server-side check to match by `callId` only; if an alert already exists for that call it now `UPDATE`s the row with a merged, deduplicated keyword set instead of inserting a new row
  - Added `mergeKeywordsJson` helper that unions two JSON keyword arrays with deduplication
  - Client-side: `recentAlertsFlat` now deduplicates by `callId`, keeping the alert with the most keywords, as a safety net for existing duplicate rows in the database

## Version 26.04.015 - Released Mar 31, 2026

### Performance

- **Web Client — Core Web Vitals improvements (LCP, CLS, INP)**
  - **LCP (Largest Contentful Paint):** Reduced from 4.52 s → ~1.40 s
    - `alertsService` now persists the last 50 alerts to `sessionStorage` after every fetch and restores them on construction, so the Recent Alerts embed paints from cached data on the very first frame instead of waiting for an HTTP round-trip
    - The Recent Alerts embed component seeds from the service cache synchronously at init so `p.transcript-text` is visible immediately on page load
    - Replaced `white-space: pre-wrap` with `pre-line` on transcript text to reduce text-layout cost for long radio transcripts
    - Switched monospace font stack to `ui-monospace` (system alias, no download) as the leading option
    - Added `contain: layout style` to `.transcript-text` in the embed rail to isolate its layout from the rest of the page
  - **CLS (Cumulative Layout Shift):** Reduced from 0.44 → ~0.02
    - Added `content-visibility: auto` and `contain-intrinsic-size` to `.transcript-item` so off-screen paginated items reserve stable height before being painted
  - **INP (Interaction to Next Paint):** Reduced from 528 ms → ~200 ms range
    - All data-loading calls in `ngOnInit` (HTTP fetches, service subscriptions) are now deferred with `setTimeout(0)`, yielding the main thread so the browser can paint the newly activated tab before any work begins
    - The `alertsService.alerts$` BehaviorSubject subscription — which was firing synchronously with cached data and triggering expensive `updateGroupedAlerts()` on every tab click — is now also deferred into the same yielded task
    - Transcript search input debounced at 300 ms with `distinctUntilChanged` via RxJS `Subject`; previously fired an HTTP request on every keystroke
    - Added `trackBy: trackByTranscriptId` to the transcript `*ngFor` loop to prevent full list re-creation on pagination/refresh
    - Added `content-visibility: auto` to `.stats-section` and `.stats-counters` to skip layout/paint of off-screen chart sections during Stats tab initial render
    - Removed `console.log` from `loadTranscripts` hot path

### New

- **Admin — Download Rate Limiting: enable/disable toggle**
  - Replaced the "set to 0 to disable" pattern with an explicit enable/disable slide toggle in Admin → Options → Audio Security
  - When the toggle is off, Max Downloads and Window Duration fields are hidden and their validators are cleared — the form is always valid by default
  - When the toggle is on, both fields appear with their configured defaults (100 downloads / 60-minute window)
  - On save, if the toggle is off, `maxDownloadsPerWindow` is written as `0` to the server so existing backend logic is unchanged

- **Web Client — Scan Lists: add to list from Channels and Favorites**
  - Every talkgroup row in the Channels and Favorites tabs now has a `playlist_add` icon button
  - Clicking it opens an anchored dropdown listing all scan lists with a green checkbox for lists the talkgroup is already in — click to toggle in or out
  - A "New list…" option at the bottom creates a new scan list and immediately adds the talkgroup to it
  - Clicking anywhere outside the dropdown closes it
  - The dropdown appears in both the Channels tab and the Favorites tab (shared row template)

- **Web Client — Scan Lists: drag-to-reorder**
  - Scan list cards can now be reordered by dragging the `⠿` handle on the left of each card header
  - Uses Angular CDK drag-drop with vertical-axis lock; a dashed green placeholder marks the drop target
  - The favorites-derived list cannot be dragged
  - New order is auto-saved to the server immediately on drop

- **Mobile — Scan Lists: drag-to-reorder**
  - Scan list cards in the Scan Lists tab now support drag-to-reorder via a `drag_indicator` handle on the left of each card header
  - Uses Flutter's `ReorderableListView` with `ReorderableDragStartListener`; custom handles replace the default built-in handles
  - The favorites-derived list cannot be dragged
  - New order is persisted to both local storage and the server on drop

### Fixed

- **Admin — Audio Encryption toggle: reliable disable when no relay API key**
  - Removed the unreliable `[disabled]` template binding on the Audio Encryption slide toggle; the control is now properly enabled/disabled through Angular's reactive form API in the component
  - When the Relay Server API Key is blank or cleared after the toggle was already on, the toggle automatically turns off and disables — preventing an invalid saved state
  - The warning banner below the section heading is still shown when no API key is present

- **Admin — Options form invalid on fresh config**
  - `downloadWindowMinutes` was initialized with `?? 60` (nullish coalescing), but the Go server returns `0` for fields that have never been set; `0 ?? 60` resolves to `0`, which immediately failed `Validators.min(1)` and made the entire Options form invalid before the user touched anything
  - Changed to `|| 60` so that `0` (unset) correctly falls back to the default of `60`

- **Web Client — Favorites: tag favorite showed all system talkgroups**
  - When a tag was starred (favorited), the Favorites detail pane was still rendering all talkgroups in the system because the split-view detail pane always called `groupTalkgroupsByTag()` regardless of nav mode
  - Fixed by switching the detail pane's `*ngFor` source to `getFavoriteTagGroupsForSystem()` when in favorites mode
  - Also fixed a secondary bug in `getFavoriteTagGroupsForSystem`: a favorited tag's talkgroups were additionally filtered by `favoriteTalkgroups.has(tg.id)`, so favoriting a tag (with no individual talkgroup favorites) showed nothing; now all talkgroups under a favorited tag are shown, and individually favorited talkgroups whose tag is not starred are still included

## Version 26.04.014 - Released Mar 30, 2026

### New

- **Transcription queue depth endpoint**
  - New unauthenticated endpoint `GET /api/status/transcription-queue` returns `{"pending": N}` — the number of jobs currently waiting in the in-memory transcription queue
  - Queue depth also included in the existing `GET /api/status/performance` response as `transcription_queue_depth`
  - Useful for monitoring transcription backlog without logging into the admin panel

## Version 26.04.013 - Released Mar 30, 2026

### Fixed

- **Transcription: short calls on tone-detection-enabled talkgroups no longer bypass minimum duration**
  - Calls on tone-detection-enabled talkgroups that had no tones detected and were shorter than the configured minimum call duration were silently bypassing the minimum duration check and getting queued for transcription
  - These calls are now correctly skipped, consistent with non-tone-detection talkgroups
  - Calls that do have tones detected continue to use the existing remaining-audio logic unchanged

- **Transcription: duration check now uses original audio instead of converted audio**
  - `getCallDuration` was probing `call.Audio` (AAC-converted audio) to measure duration, which would fail or return incorrect results for servers not using audio conversion
  - Duration is now measured from `call.OriginalAudio` first, with `call.Audio` as a fallback — matching the same audio precedence used by the transcription workers themselves

## Version 7.0 Beta 9.7.26 - Released Mar 28, 2026

### New

- **Audio Encryption (AES-256-GCM)**
  - Available to registered servers only — prevents unauthorized scraping and rebroadcasting of audio streams
  - The encryption key is hosted exclusively on the Thinline App Server and is never visible on the client or server side
  - Authorized clients decrypt audio transparently with no audible difference
  - Downstream sends are now fired in parallel rather than sequentially

- **Download Rate Limiting**
  - Audio download requests can now be rate-limited per connection using a configurable sliding window (max downloads / window duration in minutes)
  - Configurable in Admin → Options → Audio Security
  - Set max downloads to 0 to disable

### New

- **Web Client — Classic / Legacy View toggle**
  - New fixed toggle button (top-right) lets users switch between the modern tab-based layout and the original classic scanner layout at any time without a page refresh
  - Both views remain mounted simultaneously using `[hidden]` instead of `*ngIf`, preserving WebSocket subscriptions, audio state, and all component state across view switches
  - View preference is saved to `localStorage` and restored on next visit
  - Classic view uses the exact original `mat-sidenav-container` architecture: Search slides in from the left, Channel Select / Settings / Alerts slide in from the right — identical to the pre-tab-era layout
  - Classic view source files (`main-legacy.component.*`, `select-legacy.component.*`) are restored verbatim from git history (commit `21a729b`) — only class names and selectors renamed to avoid conflicts

- **Web Client — Channel Select: Scan Lists tab**
  - New "Scan Lists" tab in the channel select panel alongside "Channels" and "Favorites"
  - Users can create, rename, and delete multiple named scan lists
  - Channels can be added or removed from any list; lists are persisted server-side under `users.settings`
  - Scan lists are collapsible by system and tag group, matching the Channels tab layout

- **Web Client — Channel Select: bubble/pill channel layout**
  - Talkgroups replaced the old CSS grid with full-width pill rows (`border-radius: 20px`)
  - Each pill shows the talkgroup label, name subtitle, and ID badge
  - Enabled channels highlighted with green border and background; disabled channels subdued
  - Sidebar + detail layout: systems listed on the left, talkgroup pills in the right detail panel, grouped by tag with collapsible tag headers

- **Web Client — Channel Select: compact toolbar redesign**
  - Search bar on its own row at the top
  - Single controls row below: enabled/total count on the left, icon-only action buttons (toggle all, systems filter, favorites bulk) on the right — replacing the previous cluttered layout

- **Web Client — Transcripts tab in Alerts screen**
  - New "Transcripts" tab alongside "Alerts" and "System Alerts" in the alerts panel
  - Displays all transcripts with system/talkgroup filters (sorted A–Z, grouped by tag), full-text search, and infinite scroll
  - Clicking anywhere on a transcript card plays the audio for that call
  - Pulls data via the same API path as the web app transcript list
  - Tab bar redesigned with a visible active indicator/border

- **Admin — Alerts enabled toggle per system and talkgroup**
  - New toggle on each system and talkgroup config card to enable or disable alerts (and transcription) for that entity
  - Toggle is surfaced directly in the system/talkgroup list rows — no need to open the edit card
  - When alerts are disabled for a system or talkgroup, all existing user alert preferences for that entity are automatically deleted from the database (migration runs on save)
  - Channels with alerts disabled are excluded from the alerts preferences UI for all users

- **Mobile — Per-channel notification sounds**
  - Users can select a distinct alert sound per channel and per tone set within that channel
  - Accessible from App Settings → Notification Sounds (renamed from "Notification Sound")
  - The global default sound appears at the top; systems and tag groups below it are collapsed by default, sorted the same as Alert Preferences
  - Tapping anywhere on a system or tag row expands or collapses it
  - The same bottom-sheet sound picker used for per-channel sounds is also used for the global default

- **Mobile — Transcripts tab in Alerts screen**
  - New "Transcripts" tab in the mobile alerts screen alongside "Alerts" and "System Alerts"
  - Displays transcripts with system/talkgroup filter chips (sorted A–Z, tag-separated), search bar, pull-to-refresh, and infinite scroll
  - Tapping anywhere on a transcript card plays the audio for that call
  - Tab bar updated with a visible bottom border/indicator on the active tab

- **Mobile — Scan Lists (replaces Favorites as multi-list system)**
  - Favorites are preserved in the backend; front-end now exposes them as one of potentially many user-defined "Scan Lists"
  - Users can create, rename, and delete multiple scan lists; each list stores a collection of channels
  - New "Scan Lists" tab in the channel select screen alongside "Channels"
  - Channel items in the Scan Lists tab shown as full-width round-bubble pills with name subtitle, ID badge, and tag-color header grouping; remove icon is red
  - Scan list data persisted server-side via `users.settings` and synced across devices
  - Key-press beep plays when toggling a channel in or out of a list

- **Mobile — Edit List mode in Channels tab**
  - New edit mode in the Channels tab: user selects a scan list, then taps channels to add or remove them from that list
  - Visual checkmark on each channel indicates membership in the selected list
  - Tag group headers show full / partial / no-check state; tapping the tag header bulk-adds or bulk-removes all channels in that tag from the list
  - Sticky banner at the top of the screen shows which list is being edited with a Done button

- **Mobile — Channel tab full-width bubble layout**
  - Replaced the grid layout in the Channels tab with full-width round-bubble list items matching the Scan Lists tab style
  - Each bubble shows the talkgroup label, name subtitle, ID badge, enabled/disabled state, and favorite star
  - Background uses the same black card style as the Scan Lists tab for visual consistency

- **Mobile — Channels tab top section redesign**
  - Compact two-row layout: search bar on top, then a single row with enabled/total count on the left and three icon-only action buttons (toggle all, systems filter, edit list) on the right
  - Replaced the previous cluttered arrangement of separate stat chips and labeled buttons

- **Web Client — Mobile browsers: scanner UI blocked; account hub**
  - Detects common phone/tablet user agents (Android, iPhone, iPad, iPadOS “desktop” Safari with touch, and similar mobile UAs)
  - After login—or whenever the scanner would normally appear—mobile users see a **Mobile Web Hub** instead of the new tabbed scanner or classic `mat-sidenav` layout: brief notice to use the **native app** or a **desktop browser**, Play Store / App Store badges (same store URLs as the existing native snackbar), and **Sign out**
  - When **user registration** and **Stripe paywall** are enabled: **Subscribe**, **Change plan**, and **Manage billing or cancel** (Stripe Customer Portal, including subscription cancellation) mirror the billing actions in App Settings
  - **`/register`** and **`/verify`** are unchanged and remain available on mobile for registration and email verification
  - **System admin** (`/admin`) is not available on mobile browsers (`canActivate` guard redirects to `/`); **group admin** routes are unchanged
  - The delayed “use native app” `MatSnackBar` is not shown on mobile, since the hub already links to the stores

### Changes

- **User Accounts — Force password reset on next login (Issue #23)**
  - Added a per-user `Require Password Reset on Next Login` flag in Admin → Users
  - Admin-triggered password resets now automatically mark the user to change their password at next sign-in
  - User login now returns a password-reset-required state and blocks normal app access until the user sets a new password

- **Web Client — Channel Select: hide system disables its talkgroups**
  - When a system is hidden via the Systems Visibility dialog, all of its talkgroups are immediately forced off in the livefeed map
  - New talkgroups added to a hidden system via config updates are also forced off on merge

- **Mobile — Hide system disables its talkgroups**
  - Hiding a system in the channel select now forces all of its talkgroups off immediately
  - Config update merges also check hidden system state and force new talkgroups in hidden systems off automatically

- **Web Client — Classic view: Channel Select uses new bubble UI**
  - The classic view's channel select sidenav now uses the new `rdio-scanner-select` component (bubbles, Scan Lists, tag grouping) instead of the legacy grid-based select

- **Web Client — Classic view: Recent Alerts beside the scanner (stylesheet)**
  - `RdioScannerMainLegacyComponent` only listed `common.scss` and `main.component.scss` in `styleUrls`, so **`main-legacy.component.scss` was never applied** — the `.scanner-layout` flex row rules lived only in that file, which caused the Recent Alerts column to stack **below** the scanner on all viewports
  - **`./main-legacy.component.scss`** is now included in `styleUrls` so the intended side-by-side scanner + alerts layout is active again

- **Web Client — Config timing fix: buttons and tabs appear without page refresh**
  - Both `main.component` and `main-legacy.component` now seed `this.config` from `rdioScannerService.getConfig()` at `ngOnInit`, immediately after mounting
  - Fixes Alerts, Transcripts, Stats tabs and the legacy Alerts button not appearing until a page refresh when the WebSocket config event fires before the component subscribes

- **Mobile — App Settings: Notification Sounds box colour**
  - The Notification Sounds settings box is now grey (matching all other menu items) instead of black

- **Web Client — Per-channel sounds section styling**
  - Per-channel sounds section redesigned to match the mobile look: collapsible systems, white sound text in dropdowns, cleaner layout consistent with Alert Preferences

### Fixes

- **Admin — Radio Reference import: all talkgroups now imported correctly**
  - "All Categories" checkbox now visually selects all categories in the list immediately on first click
  - Backend now writes talkgroups directly to the database on import rather than staging them, fixing a bug where only 3 of an expected 50+ talkgroups were saved
  - System and site imports use the same direct DB write path
  - UI refreshes the system form data after import so the imported talkgroups are immediately visible without navigating away

- **Web Client — Alert preferences: systems with alerts disabled no longer shown**
  - Systems and talkgroups with `alertsEnabled = false` are now excluded from the user-facing alert preferences list on both web and mobile
  - Does not affect the channel select for live listening — only the alerts/transcription preference UI

- **Web Client — Classic view: Channel Select, Playback, Alerts, Settings buttons now functional**
  - Previously, clicking these buttons emitted `@Output` events that the parent component never handled, so the panels never opened
  - Fixed by wiring the `mat-sidenav` open/close calls in the root `rdio-scanner.component` to handle `(openSelectPanel)`, `(openSearchPanel)`, `(openSettingsPanel)`, and `(openAlertsPanel)` events emitted by the legacy main component — exactly matching the original pre-tab architecture

---

## Version 7.0 Beta 9.7.25 - Released Mar 27, 2026

### Performance

- **Server — Startup time (large systems)**
  - `Systems.Read` now loads all sites, talkgroups, and units in **4 total queries** regardless of system count, down from 3N+1 sequential queries inside a single transaction (e.g. 10 systems: 31 queries → 4 queries)
  - `fetchRadioReferenceAPIKey` moved to a background goroutine — no longer blocks server startup waiting on a network call (up to 10 s saved on cold start)
  - Startup timing now logged: database load time per slow reader (>500 ms) and total server-ready time appear in the event log

- **Server — CPU efficiency**
  - Keyword regex patterns are compiled once per pattern for the lifetime of the process and cached on the `KeywordMatcher` singleton; previously compiled fresh for every keyword on every transcribed call
  - `cleanupOldAlerts` is now rate-limited to at most once per hour via an atomic timestamp; previously a goroutine was launched on every single alert insert, potentially firing dozens of times per minute during tone storms
  - `sendAlertNotification` now snapshots matching clients under the shortest possible lock window and releases the mutex before sending on channels; previously the global clients map lock was held for the entire fan-out
  - ffprobe audio duration computed during tone detection is now propagated back to the original call struct, preventing a redundant ffprobe invocation during transcription duration checks

- **Server — Database hot paths**
  - Group admin subscription status lookup is now O(1) via a `groupAdmins map[uint64]*User` index maintained alongside the users map; previously `GetAllUsers()` was called and scanned linearly on every push notification sent to a billing group
  - Invalid FCM token cleanup is now O(1) via a `tokenIndex map[string]*DeviceToken` keyed by FCM token value; previously a nested scan over all users and all their tokens was performed per invalid token reported by the relay server
  - Keyword match database writes are now batched into a single multi-row `INSERT` per transcription; previously one `INSERT` per match per user
  - Client backlog send (`sendAvailableCallsToClient`) now fetches up to 1000 calls in 3 bulk queries instead of N individual `GetCall` round-trips (each of which opened a transaction and ran 2 queries)

### New

- **TLR Time Sync — standalone clock synchronisation client**
  - New separate tool (`tlr-time-sync`) for keeping SDR-Trunk machine clocks aligned with the TLR server, improving duplicate call detection accuracy
  - Queries the new `GET /api/time` endpoint, applies NTP-style round-trip compensation (offset = serverTime − (t1+t3)/2), and sets the OS system clock
  - Takes multiple samples per sync cycle (configurable, default 4) and uses the lowest-RTT sample for the most accurate measurement
  - Dead-zone filter: offsets within half the RTT are treated as measurement noise and skipped
  - Exponential back-off after repeated failures (5 s → 10 s → 20 s … capped at 10 minutes)
  - Installs as a native system service on all platforms: Windows Service (LocalSystem), Linux systemd, macOS LaunchDaemon — auto-starts at boot, no recurring privilege prompts
  - Configured via `tlr-time-sync.ini` (server URL, sync interval, sample count, failure threshold)
  - Permission-denied errors logged with a clear actionable message
  - Lives in its own repository; excluded from the TLR repo via `.gitignore`

- **Server — `GET /api/time` endpoint**
  - New lightweight endpoint returning the server's current UTC time as a nanosecond Unix timestamp (`{"unix_ns": ...}`)
  - No authentication, no database access — intentionally minimal so it remains accurate under heavy server load
  - Used by the `tlr-time-sync` client; registered outside the rate-limiting and security-header middleware stack

### Changes

- **Server — Push notifications: OneSignal removed, FCM only**
  - OneSignal is no longer supported as a push provider
  - The device registration endpoint now requires `fcm_token` and rejects any registration without one; all remaining legacy OneSignal tokens for the user are deleted on registration
  - At push-send time, any device token without an FCM token (`PushType == "onesignal"` or `FCMToken == ""`) is detected as legacy, deleted from the database immediately, and the user is emailed once per event to update their app — regardless of how many legacy devices they have
  - New email: **"Action Required: Update the App"** — informs the user their push notifications have stopped and instructs them to update from the App Store or Google Play; sent automatically, no admin action required
  - `RemoveAllOneSignalTokensForUser` renamed to `RemoveAllLegacyTokensForUser` with updated detection logic
  - `tokenIndex` on `DeviceTokens` now keys by `FCMToken` so invalid-token responses from the relay server are matched correctly

---

## Version 7.0 Beta 9.7.24 - Released Mar 22, 2026

### Improvements

- **Audio conversion — processing chain overhaul**
  - Audio conversion modes now use a full broadcast-quality processing chain: high-pass filter (120 Hz), 4:1 compressor (8 ms attack / 80 ms release), FFT denoiser (`afftdn`), EQ cut at 250 Hz (−3 dB), presence boost at 3 kHz (+5 dB), low-pass at 3.2 kHz, loudnorm, and a hard limiter at −1 dBFS
  - **Mode 2 (normalization):** loudnorm target −14 LUFS, LRA 11 (natural dynamics)
  - **Mode 3 (loud normalization):** loudnorm target −14 LUFS, LRA 3 (tight broadcast leveling)
  - Output bitrate changed to 48 k AAC (was 32 k)
  - ffmpeg version detection regex aligned with upstream rdio-scanner for consistency
  - Admin UI description simplified to match upstream wording

- **Audio conversion — transcription enhancement option**
  - New admin toggle: **Transcription Audio Enhancement** — pre-processes audio before transcription using noise reduction (`afftdn`) and dynamic compression
  - Outputs 16 kHz mono WAV to the transcription pipeline (optimal format for Whisper, Google, Azure, and AssemblyAI)
  - Processing runs after the transcription snapshot (Stage 3.5) and before AAC conversion (Stage 4), so stored audio and transcription audio are processed independently
  - Has no effect if ffmpeg is not installed

- **Client — Transport & status UI**
  - ThinLine Radio logo moved from toolbar center to the top-right header alongside the Admin and Sign Out buttons
  - Volume slider moved into the toolbar right zone where the logo previously sat
  - Volume control redesigned: flat single-row layout (no box/border) — `Volume` label → speaker icon → slider → percentage — matching the visual style of the status strip meta items

- **Auth screen — dark theme**
  - Full dark theme applied across the entire login / registration screen: `#0f0f0f` screen background, `#1a1a1a` card, `#cc0000` red accents on tabs, form field outlines, and links
  - Angular Material form field outlines, floating labels, and hint text overridden for dark backgrounds via `::ng-deep`
  - ThinLine Radio `logo-banner.png` added as a faint watermark at the bottom of the auth card

- **Auth screen — registration success flow (issue #132)**
  - "Check Your Email" verification notice now appears whenever `emailServiceEnabled` is not explicitly `false` (previously was hidden when the config flag was `undefined` / not yet loaded, leaving users on a blank screen)
  - "No email service" fallback only shown when the flag is explicitly `false`
  - "Continue to Sign In" button always visible after successful registration

- **Admin — Push Notification API key dialog (issue #130)**
  - "Update API Key" button no longer hidden off-screen: dialog panel is now bounded to `90vh` with Angular Material keeping the title and actions bar always in view; content area constrained to `calc(90vh - 130px)` and scrolls independently
  - Removed the "Localhost Access Required" warning notice — the dialog is accessible from any admin session
  - Update flow now judges success on the HTTP status code (`2xx`) rather than a `success` flag in the response body, preventing false "failed to update" errors when the relay server returns `204 No Content`
  - Dialog closes immediately on a successful update (no intermediate "API Key Created" screen); the parent snackbar confirms the result
  - Configuration is automatically saved after a key is generated, updated, or recovered — no manual save step required

- **Admin — Registration codes (issue #138)**
  - Admins can now assign a human-readable **Label** to each registration code for easier tracking
  - Custom registration codes can be entered manually; leave blank to auto-generate
  - New codes appear in the list immediately after creation without closing and reopening the dialog
  - "Add Registration Code" form layout refactored to a two-row grid — eliminates overlap between the "One-time use" checkbox and the "Add Code" button

- **Server — Transcription health checks (issue #139)**
  - Removed `/health` endpoint checks for all OpenAI-compatible transcription providers
  - `IsAvailable()` always returns `true`; errors are handled per-job with retries instead of permanently disabling the transcription queue at startup
  - Allows third-party providers (Groq, Together AI, etc.) that do not expose a `/health` endpoint to work without modification

---

## Version 7.0 Beta 9.7.22 - Released Mar 19, 2026

### Improvements

- **Client — Channels tab**
  - Master–detail layout: searchable system sidebar, single-system detail with tags and talkgroups, full-width dark board styling aligned with other tabs
  - **All systems** / **Favorites** segment for the sidebar list
  - Replaced separate **Fav on** / **Fav off** with one compact **Favs on** / **Favs off** control (toggles all favorited talkgroups; respects partial state)

- **Client — Alert preferences**
  - Same master–detail pattern (sidebar + detail) with search
  - Tag rows: stable `trackBy`, immutable expand-state map updates, and header clicks that ignore All/Some/None and Enable/Disable so expand/collapse works on first try

- **Client — Board tabs & alerts**
  - Main tabs: **Alerts**, **Transcripts**, and **Stats** are top-level tabs after **Channels** (before **Settings**); inner Alerts panel is **Alerts** + **Preferences** only
  - Realtime alert fetch / notification / sound limited to embed and main Alerts+Preferences instances (avoids duplicate toasts when Transcripts/Stats panels are mounted)

- **Client — Transport & status UI**
  - **ThinLine** `logo-banner.png` centered in the flexible area of the transport bar (opaque PNG on dark toolbar)
  - **Replay last** transport button removed
  - **Full screen** remains next to **Hold talkgroup**; **output volume** control moved into the status row (LINK / time / listeners / queue)

---

## Version 7.0 Beta 9.7.21 - Released Mar 14, 2026

### Bug Fixes

- **PostgreSQL: connection pool exhaustion causing database to appear unreachable**
  - Fixed transaction leak in `GetCall()` — when a system or talkgroup lookup failed, the open transaction was never rolled back, holding a DB connection with locks until PostgreSQL timed it out. Under load these would stack up and exhaust the pool
  - Fixed `sendAvailableCallsToClient()` — previously opened up to 1,000 simultaneous transactions (one per call) while holding an outer cursor open, capable of draining the entire connection pool in a single client connect event. Now collects all call IDs first, closes the cursor, then processes sequentially
  - Added `SetConnMaxIdleTime(5 minutes)` to the connection pool — idle connections were previously held open indefinitely (up to 30 minutes), keeping PostgreSQL backend processes alive unnecessarily. Idle connections are now returned after 5 minutes
  - Halved max idle connections from `maxConns` to `maxConns/2` to reduce steady-state PostgreSQL backend load
  - Files modified: `server/call.go`, `server/controller.go`, `server/database.go`

- **PostgreSQL: SQL syntax errors on log inserts with quoted system/talkgroup names**
  - Log messages containing single quotes (e.g. system names like `'OH Cuyahoga GCRN'`, tone set names like `'Brookfield'`, `'Weathersfield 41'`) were breaking the SQL string and causing every log insert to silently fail
  - Root cause: `migrations.go` log migration used `fmt.Sprintf` with `%s` string interpolation instead of parameterized queries
  - Fixed: switched to `$1, $2, $3, $4` parameterized query
  - Files modified: `server/migrations.go`

- **PostgreSQL: partial options commit with no error returned**
  - The `Options.Write()` `set()` closure silently swallowed write errors — if any option key failed to write, the outer `err` variable was overwritten by the next `json.Marshal` call (which almost always succeeds), making the failure invisible. The transaction would then commit successfully with some keys missing
  - Fixed: rewrote `set()` to use a dedicated `setErr` sentinel that stops further writes on first failure, rolls back the transaction, and propagates the error to the caller
  - Also switched all `UPDATE`/`INSERT` queries in `set()` from `fmt.Sprintf` string interpolation to `$1/$2` parameterized queries
  - Files modified: `server/options.go`

- **PostgreSQL: external API data interpolated directly into SQL**
  - `transcription_queue.go`: `result.Language` (from external transcription API) and `result.Confidence` were string-interpolated into INSERT/UPDATE queries via `fmt.Sprintf`. Switched to fully parameterized queries for both PostgreSQL and SQLite paths
  - `call.go`: `AudioFilename`, `AudioMime`, and `TranscriptionStatus` were interpolated into the calls INSERT via `fmt.Sprintf`. Moved to parameterized arguments (`$2`, `$3`, `$6` for PostgreSQL; `?` for SQLite)
  - Files modified: `server/transcription_queue.go`, `server/call.go`

- **Transaction cleanup: missing rollbacks on error paths**
  - `admin.go`: missing `tx.Rollback()` after a failed `tx.Commit()` on user deletion
  - `seeds.go`: missing `tx.Rollback()` after failed `tx.Commit()` in both `seedGroups()` and `seedTags()`
  - Files modified: `server/admin.go`, `server/seeds.go`

---

## Version 7.0 Beta 9.7.20 - Released Mar 11, 2026

### Bug Fixes

- **Docker build: fix `selfsigned@2.4.1` 400 Bad Request from npm registry**
  - The `selfsigned@2.4.1` tarball returns HTTP 400 from the npm registry, breaking `npm install` during Docker builds
  - Added `overrides` in `client/package.json` to pin `selfsigned` to `2.4.0`
  - Updated Dockerfile from `node:16-alpine` (EOL) to `node:18-alpine`
  - Committed `client/package-lock.json` (was previously gitignored) for reproducible Docker builds
  - Files modified: `Dockerfile`, `client/package.json`, `client/package-lock.json`, `.gitignore`

---

## Version 7.0 Beta 9.7.19 - Released Mar 11, 2026

### Improvements

- **Admin: audio conversion quality warning added to Options page**
  - A warning is now displayed on the Audio Conversion setting informing users that enabling conversion on already-compressed source audio (MP3/M4A) will re-encode and degrade quality
  - Recommends only enabling conversion when the source sends raw/WAV audio or normalization is needed
  - Audio conversion settings reverted to rdio-scanner-master defaults (AAC 32kbps, M4A output)
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`, `server/version.go`

---

## Version 7.0 Beta 9.7.18 - Released Mar 10, 2026

### New Features

- **Admin: audio fingerprint deduplication controls added to the Options page**
  - The fingerprint dedup toggle, threshold, and time window are now configurable directly from the admin UI under the duplicate detection section
  - Fingerprint deduplication defaults to **off**. Enable it only when multiple feeders upload the same transmission (e.g. two SDRs covering the same system). Single-feeder systems should leave it disabled
  - When enabled, the threshold (Hamming distance 0.0–1.0, default 0.25) and time window (ms, default 5000) are shown
  - Files modified: `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

---

## Version 7.0 Beta 9.7.17 - Released Mar 10, 2026

### Bug Fixes

- **Duplicate detection: fingerprint cache causing false-positive call drops on single-feeder systems**
  - The in-memory fingerprint cache TTL was hardcoded at 30 seconds in `NewController`, meaning it was always 30 seconds regardless of what the admin configured for `audioFingerprintTimeFrame`. The cache was initialized before `Options.Read()` ran, so the admin setting was never applied
  - The 30-second window caused consecutive legitimate calls on the same talkgroup to be compared against each other. On busy channels with short transmissions (1–4 fingerprint integers), the adaptive threshold (+0.15 for <5 integers) was permissive enough to match different calls as duplicates, silently dropping real traffic
  - Fixed: the fingerprint cache is now re-initialized in `Start()` after options load, using `AudioFingerprintTimeFrame` from the admin settings
  - Fixed: `audioFingerprintTimeFrame` default reduced from 30,000ms to 5,000ms
  - Fixed: fingerprint similarity comparison is now skipped when either fingerprint has fewer than 3 integers (< 96 bits) — not enough data for a reliable comparison. Previously these short fingerprints received a +0.15 threshold boost that made false positives near-certain on short radio transmissions
  - Fixed: adaptive threshold boosts reduced — +0.05 for 3–4 integers (was +0.15), +0.03 for 5–9 integers (was +0.08)
  - Fixed: fingerprint comparison is now reliable enough that `audioFingerprintEnabled` remains `true` by default — the root cause was the bugs above, not the feature itself
  - Files modified: `server/controller.go`, `server/defaults.go`, `server/audio_fingerprint.go`

---

## Version 7.0 Beta 9.7.16 - Released Mar 10, 2026

### New Features

- **Duplicate Detection: audio fingerprinting for content-based duplicate suppression**
  - The existing duplicate detection relied purely on metadata (system, talkgroup, and timestamp window). Calls arriving outside the timestamp window, from recorders with slightly mismatched clocks, or with different audio durations could slip through and play for listeners twice
  - Added a spectral audio fingerprinting engine (`server/audio_fingerprint.go`) that generates a compact `[]int32` fingerprint from each call's audio content. The algorithm normalises audio to 11025 Hz mono via FFmpeg (`dynaudnorm`), divides it into overlapping ~0.37 s frames, computes FFT band energies across 8 logarithmically-spaced frequency bands (200–3500 Hz), and encodes temporal spectral changes as bits packed into int32 values. Two recordings of the same transmission — regardless of noise floor, signal strength, or codec differences — produce fingerprints with low Hamming distance; unrelated audio produces ~50% bit difference
  - Duplicate detection now runs in two layers after the existing metadata checks pass:
    - **In-memory cache (race condition layer):** catches simultaneous uploads that arrive before either call is committed to the database. The cache check is atomic under a mutex. Each entry stores both the radio call timestamp and the fingerprint. Two checks are applied: (1) if the incoming call's radio timestamp is within the metadata window of any cached entry on the same system/talkgroup → duplicate, regardless of fingerprint (handles P25 digital audio where different decoders produce spectrally different but identical-content audio); (2) if Hamming distance is below threshold → fingerprint duplicate
    - **Database query (delayed upload layer):** queries stored fingerprints over a wider 30-second window to catch out-of-order or delayed uploads that arrived after the cache TTL expired
  - Fingerprint comparison uses a **bidirectional sliding window** (±5 integer positions ≈ ±4 seconds) so recordings of the same transmission where one recorder started a few seconds earlier or later are correctly identified as duplicates even when both fingerprints are the same length
  - **Adaptive threshold** for short clips: calls under 5 seconds produce only 3–4 fingerprint integers, making raw Hamming distance unreliable. The threshold is automatically relaxed (+0.15 for <5 integers, +0.08 for 5–9 integers) so very short transmissions from different receivers are still correctly matched
  - **Patch talkgroup emit suppression:** when the same transmission arrives on two patched talkgroups (e.g. FINDLAY and POST41), both calls are saved to the database (history preserved on both talkgroups) but only the first is streamed to connected clients. A secondary `EmitFingerprintCache` keyed by system ID compares fingerprints cross-talkgroup at emit time and suppresses the duplicate stream. Logged as `patch duplicate suppressed at emit`
  - Three new admin options (all on by default): **Audio Fingerprint Enabled** (toggle), **Fingerprint Threshold** (Hamming distance 0.0–1.0, default 0.25), **Fingerprint Time Frame** (ms window for DB query, default 30000)
  - The `audioFingerprint` column is added to the `calls` table automatically on startup via the standard migration path
  - Log messages distinguish detection layer: `duplicate (fingerprint-cache)` for the in-memory hit, `duplicate (fingerprint)` for the DB hit, `patch duplicate suppressed at emit` for cross-talkgroup patch suppression
  - Files modified: `server/audio_fingerprint.go` (new), `server/call.go`, `server/controller.go`, `server/options.go`, `server/defaults.go`, `server/migrations.go`, `server/database.go`

---

## Version 7.0 Beta 9.7.15 - Released Mar 8, 2026

### Bug Fixes

- **Upload: `signal_jobid` field not parsed — always stored as empty**
  - The upload parser matched `signal_jobID` (capital ID) but uploaders send `signal_jobid` (all lowercase). The field was visible in raw logs but always showed `SignalJobId=""` in parsed logs and was never stored in the database
  - Added `signal_jobid` as an additional case alongside `signal_jobID` so both capitalizations are accepted
  - Files modified: `server/parsers.go`

- **Upload logging: consolidated from ~20 lines per upload to 2**
  - Each call upload logged one line per multipart header and one per field, producing 20–30 log lines per upload that made logs difficult to read
  - The RAW log now collects all fields into a single pipe-separated line. The PARSED log is also a single line with all metadata. Both `UPLOAD` and `TR-UPLOAD` paths updated
  - Files modified: `server/api.go`

---

## Version 7.0 Beta 9.7.14 - Released Mar 8, 2026

### New Features

- **Talkgroup: cross-channel voice association for agencies that page on one TGID and dispatch on another**
  - Some agencies transmit paging tones on a dedicated signalling channel (TGID A) and then conduct the voice dispatch on a separate tactical or dispatch channel (TGID B). Because the existing pending-tones system keys on the same talkgroup, tones detected on TGID A were never attached to voice calls that arrived on TGID B, resulting in alerts without audio or transcription
  - Added three optional per-talkgroup fields: **Linked Voice Channel** (the radio ID of the voice talkgroup to watch), **Voice Watch Window** (seconds, default 30), and **Minimum Voice Duration** (seconds, to filter mic clicks and squelch tails on the linked channel). When tones fire on a talkgroup that has a Linked Voice Channel configured, the server registers a second pending-tones watch entry keyed to the voice talkgroup. The first voice call arriving on that talkgroup within the watch window — and meeting the minimum duration — automatically receives the tones and triggers the full tone alert with audio and transcription. When claimed, the source talkgroup's own pending entry is also cleared to prevent a duplicate alert. All fields default to `0` which disables the feature; talkgroups without a linked voice channel behave exactly as before
  - Configured per-talkgroup in the admin UI under **Systems → [System] → [Talkgroup] → Linked Voice Channel**. The Voice Watch Window and Minimum Voice Duration fields are only shown when a linked channel is configured
  - Closes [#103](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/103)
  - Files modified: `server/tone_detector.go`, `server/talkgroup.go`, `server/controller.go`, `server/migrations.go`, `server/database.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html`

- **Talkgroup: per-talkgroup alert cooldown to suppress double-page notifications**
  - Departments that always double-page (tone out, message, then repeat) generated two push notifications per incident. There was no way to suppress the second without disabling alerts entirely
  - Added an `alertCooldownSeconds` field to talkgroups. When set to a value greater than zero, tone alert push notifications on that talkgroup are suppressed for the configured number of seconds after the first alert fires. The alert DB record is still written on both pages so history is preserved — only the push notification is held back. Setting the value to `0` (the default) disables the cooldown entirely, preserving existing behaviour for all talkgroups
  - Cooldown state is tracked in memory on the `AlertEngine` and resets on container restart, which is intentional — cooldown windows are short (typically 30–300 seconds) and do not need to survive restarts
  - Configured per-talkgroup in the admin UI under **Systems → [System] → [Talkgroup] → Alert Cooldown**
  - Closes [#113](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/113)
  - Files modified: `server/talkgroup.go`, `server/alert_engine.go`, `server/migrations.go`, `server/database.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html`

### Bug Fixes

- **Admin: system admin SSO — access admin panel directly from the main TLR UI**
  - System admin users (`systemAdmin = true`) previously had to navigate to `/admin` separately and enter the admin password. There was no connection between their TLR user account and the admin panel
  - Added a one-click **Admin** button in the main TLR UI (shown only to system admin users, next to Sign Out). Clicking it exchanges the user's PIN for a short-lived admin JWT via the new `POST /api/admin/sso` endpoint, then opens `/admin?sso_token=...` in a new tab — which logs in automatically the same way Central Management's one-click login does. The Central Management one-click path (`CMAdminTokenHandler`) is completely unaffected
  - Added a **Disable Admin Password Login** toggle in Admin → Options → Admin Access. When enabled, the password form on `/admin` is hidden and all password-based login attempts return 403. Admin access remains available via system admin SSO and Central Management. The toggle includes a lockout warning — it should only be enabled when at least one System Admin user exists
  - `isSystemAdmin` is now included in the `/api/user/login` response so the main UI knows immediately after login whether to show the Admin button, without a separate API call
  - The `isSystemAdmin` flag is persisted in `localStorage` so the Admin button persists across page reloads without re-fetching
  - Closes [#15](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/15) (partial — IP allowlist is a separate feature; this closes the SSO access request)
  - Files modified: `server/api.go`, `server/admin.go`, `server/options.go`, `server/main.go`, `client/src/app/pages/rdio-scanner/admin/admin.component.ts`, `client/src/app/components/rdio-scanner/admin/login/login.component.ts`, `client/src/app/components/rdio-scanner/admin/login/login.component.html`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/rdio-scanner.service.ts`, `client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.ts`, `client/src/app/components/rdio-scanner/user-login/user-login.component.ts`, `client/src/app/components/rdio-scanner/main/main.component.ts`, `client/src/app/components/rdio-scanner/main/main.component.html`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

- **Transcription: configurable timeout for slow local Whisper servers**
  - Transcription requests to local Whisper servers timed out after 30 seconds because the HTTP transport's `ResponseHeaderTimeout` was hardcoded to 30 s. Whisper does not send any response headers until transcription is complete, so any call that took longer than 30 seconds to process on a slow CPU or older GPU was silently dropped as a timeout. The overall 5-minute `http.Client.Timeout` was never reached because the transport-level header timeout fired first
  - Added a **Transcription Timeout** setting (seconds) to the Transcription Settings section of the admin UI. This value is applied to both the overall HTTP client timeout and the response-header timeout so they stay consistent. Default remains 300 seconds (5 minutes). Setting to 0 uses the default. Users on slow machines can increase this to 600 seconds or more
  - Closes [#101](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/101)
  - Files modified: `server/options.go`, `server/transcription_whisper_api.go`, `server/transcription_queue.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

- **PostgreSQL: stuck transaction after admin config save silently drops all incoming calls**
  - When a config save in the admin UI triggered a mid-transaction DB error (e.g. a talkgroup referencing a group that was deleted in the same save), a missing `break` in the outer talkgroup loop allowed execution to continue against a transaction that PostgreSQL had already marked aborted (SQLSTATE 25P02). Every subsequent query in that transaction failed with "current transaction is aborted, commands ignored until end of transaction block", masking the real error. The transaction was eventually rolled back, but any `INSERT … RETURNING "talkgroupId"` that ran before the failure had already written a phantom sequence value into the in-memory talkgroup struct. Because neither the admin handler nor the controller called `Systems.Read()` after a failed write, the phantom ID persisted in memory. All subsequent calls for affected talkgroups failed with a foreign key constraint violation (`calls_talkgroupId` SQLSTATE 23503) — audio was received but never stored. A container restart was required to recover
  - Added the missing `if err != nil { break }` after the inner `groupId` loop in `Talkgroups.WriteTx` so a failed `talkgroupGroups` INSERT immediately exits the outer talkgroup loop, preventing further queries against the aborted transaction
  - Added `defer tx.Rollback()` to `Systems.Write()` using the standard Go pattern (calling `Rollback` after a successful `Commit` is a harmless no-op) to ensure the transaction is always cleaned up even in unexpected code paths
  - Both the admin config handler and the controller auto-populate path now call `Systems.Read()` after a failed `Systems.Write()` to restore a consistent in-memory state and clear any phantom IDs before the next call arrives
  - Files modified: `server/talkgroup.go`, `server/system.go`, `server/admin.go`, `server/controller.go`

- **Auto-update: update checker reports "up to date" for versions 7.0.0-beta9.7.10 and above**
  - The pre-release version comparison used a plain string comparison (`cParts[1] > rParts[1]`). Lexicographic ordering treats `"beta9.7.8"` as greater than `"beta9.7.10"` because `"8"` > `"1"` at the differing character position, so any release from `.10` onward was seen as older than `.8` or `.9` and the updater always reported the server as up to date
  - Replaced the string comparison with `comparePreRelease()`, which strips the alphabetic prefix (`beta`) then splits and compares each dot-separated segment as an integer — correctly ranking `.10` > `.8`
  - Files modified: `server/updater.go`

- **System Alerts: `column "dismissedAt" does not exist` error in no-audio, transcription, and tone-detection monitoring**
  - The no-audio, transcription-failure, and tone-detection alert queries referenced a `"dismissedAt"` timestamp column that was never added to the `systemAlerts` table. The table only has a boolean `"dismissed"` column. Every monitoring cycle logged `ERROR: column "dismissedAt" does not exist (SQLSTATE 42703)` and failed to suppress duplicate alerts or dismiss stale ones
  - Replaced all four `"dismissedAt"` references with the correct `"dismissed" = false` / `SET "dismissed" = true` expressions that match the actual schema
  - Files modified: `server/system_alert.go`

- **User Groups: Group Admin assignment UI — dialog CSS not applied, controls rendered unstyled and narrow**
  - All four dialog overlays (`codes-dialog-overlay`) were placed outside the closing `</div>` of `.user-groups-admin` in the template, making them siblings rather than descendants of that element. Because all dialog CSS rules were nested inside `.user-groups-admin` in the component SCSS, Angular's emulated view encapsulation generated selectors requiring a descendant relationship that was never satisfied. As a result no dialog styles applied at all: `position: fixed` was ignored (dialogs rendered inline), `width: 90%` had no effect, and `full-width` on `mat-form-field` elements did nothing — leaving every control squashed to its minimum intrinsic width
  - Moved the closing `</div>` to the end of the template so all dialogs are descendants of `.user-groups-admin`, restoring the correct CSS selector match for all dialog layout rules
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/user-groups/user-groups.component.html`

- **User Groups: Group Admin assignment required two dialog layers and a dropdown click to reach the user list**
  - Clicking "Assign New Group Admin" opened a second `codes-dialog-overlay` on top of the first, doubling the dark backdrop. Inside that second dialog, a `mat-select` required an additional click to open, and the search field was hidden inside the dropdown panel — three interactions before a user was visible
  - Merged the assign flow into the existing Group Admins dialog as a toggled view (`showAssignView` flag). Replaced the `mat-select` + embedded search with an always-visible search bar and a scrollable, filterable user list. Clicking a user row highlights it; a single "Assign Admin" button confirms. The dialog closes automatically on successful assignment or removal
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/user-groups/user-groups.component.html`, `user-groups.component.ts`, `user-groups.component.scss`

- **Admin: version header showed only "v" on initial page load**
  - The admin page header displayed the server version fetched via the config API, but the component initialised `version` as an empty string, so the header read "v" until the first API response arrived
  - Initialised `version` from the bundled `package.json` so a meaningful value is shown immediately, then replaced it with the authoritative server version once the config loads
  - Files modified: `client/src/app/pages/rdio-scanner/admin/admin.component.ts`, `client/package.json`

- **Interactive Setup: `role "thinline_user" does not exist` when creating database**
  - The setup wizard created the database with `OWNER thinline_user` before creating the user, causing `pq: role "thinline_user" does not exist` on first-time setup
  - Reordered operations: create the database user first, then create the database (PostgreSQL requires the owner role to exist)
  - Added password escaping for single quotes to prevent SQL syntax errors when passwords contain `'`
  - Files modified: `server/setup.go`

- **Logs: SQL syntax error when system name contains a single quote**
  - `LogEvent` built its INSERT using `fmt.Sprintf` with `'%s'` placeholders, so any log message containing a single quote (e.g. `no-audio monitoring not started for system 'Waverly Public Schools'`) produced malformed SQL and the log entry was dropped with a PostgreSQL syntax error
  - Replaced the raw string-interpolated query with a parameterized `$1/$2/$3` query so the driver handles escaping safely
  - Closes [#119](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/119)
  - Files modified: `server/log.go`

- **AssemblyAI: transcription fails with status 400 when using `universal-3-pro` model**
  - The transcription provider always sent `word_boost` regardless of model, but AssemblyAI's `universal-3-pro` does not support `word_boost` and returns HTTP 400. The correct parameter for that model is `keyterms_prompt`
  - The provider now checks the selected speech model and sends `keyterms_prompt` for `universal-3-pro` and `word_boost` for all other models (e.g. `universal-2`). The same terms list is used for both — no configuration change required
  - Closes [#118](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/118)
  - Files modified: `server/transcription_assemblyai.go`

- **AssemblyAI: word boost terms repopulate after being cleared and saved**
  - When the word boost textarea was emptied and the config was saved, the terms reappeared on next page load. The save handler only converted the textarea string to an array when the value was truthy, so an empty string was left unconverted. The backend received a string instead of an empty array, failed the type assertion, and kept the previous list unchanged
  - Removed the truthy guard so an empty string is always split and filtered, producing an empty array `[]` that correctly clears the stored list
  - Closes [#118](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/118)
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/config.component.ts`

- **Tools > Radio Reference Import: State/Province dropdown always disabled after UI overhaul**
  - The State/Province dropdown used `[disabled]="!selectedCountry"` (the full country object), while every other cascading dropdown in the same form correctly used the ID primitive: County uses `[disabled]="!selectedStateId"`, System uses `[disabled]="!selectedCountyId"`. The object-based condition is fragile — object identity can be lost on saved-state restore, and a UI refactor can easily leave the reference `null` — causing the State dropdown to remain permanently disabled even after a country was selected
  - Changed to `[disabled]="!selectedCountryId"` to match the consistent pattern used by the County and System dropdowns
  - Also added `selectedCountry` to `saveState()` / `restoreState()` so the Country `mat-select` itself reflects the correct saved selection on return visits
  - Files modified: `client/src/app/components/rdio-scanner/admin/tools/radio-reference-import/radio-reference-import.component.html`, `radio-reference-import.component.ts`

- **Admin: dragging a sortable row when clicking inside a text field moves the row instead of selecting text**
  - In the API Keys, Groups, and Tags tables each row has `cdkDrag` applied directly to the `mat-row`. CDK drag registers a global mousedown listener on the entire row, so clicking inside a text field and dragging to select text was interpreted as a row drag — the row moved and text selection was impossible
  - Added `(mousedown)="$event.stopPropagation()"` to every `td` that contains an editable `mat-form-field`, so the CDK drag listener never sees mousedown events originating inside those cells. The drag grip icon is unaffected — dragging from the `drag_indicator` icon still reorders rows normally
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.html`, `config/groups/groups.component.html`, `config/tags/tags.component.html`

- **Admin: select/dropdown option text unreadable on hover (dark text on dark background)**
  - The CDK overlay container is rendered in `<body>` outside the `.admin-dark-theme` host element, so Material's dark theme colours never reach overlay panels. The `separated-options` hover style set a dark `#2a2a2a` background without overriding text colour, producing dark text on a dark background
  - Added a global `.admin-select-panel` CSS class in `styles.scss` (dark background, light text, correct hover and selected states). Provided `MAT_SELECT_CONFIG` in `admin.module.ts` so every `mat-select` in the admin module automatically receives this panel class without requiring per-template changes. The RR import location dropdowns carry both `admin-select-panel` and `separated-options` for their additional border decoration
  - Files modified: `client/src/styles.scss`, `client/src/app/components/rdio-scanner/admin/admin.module.ts`, `admin/tools/radio-reference-import/radio-reference-import.component.html`, `radio-reference-import.component.scss`

- **Tools > Import Units / Import Talkgroups: saving after import attempts to delete all users**
  - Every config event emitted from the Tools panel was passed with `{ isImport: true }`, which marked the config form as a full destructive import. When the user clicked Save after importing units or talkgroups, the backend entered the full-import code path and attempted to delete every user account — failing with PostgreSQL foreign key violations on `deviceTokens` and `userAlertPreferences`
  - The full-import flag is only appropriate for the Import/Export Config full restore, which already calls `saveConfig(config, true)` directly and does not use this event. Changed the Tools panel config event to `isImport: false` so Import Units and Import Talkgroups saves only update system/unit/talkgroup data and never touch users
  - Files modified: `client/src/app/components/rdio-scanner/admin/admin.component.html`

---

## Version 7.0 Beta 9.7.12 - Released Mar 4, 2026

### Bug Fixes

- **Billing: Tax Collection Mode not showing saved value after page refresh**
  - `taxMode` and `stripeTaxRateId` were missing from `newUserGroupForm()` in `admin.service.ts`, so when the admin page reloaded and rebuilt the form from the API response those fields were never populated — the dropdown always fell back to "None" regardless of what was saved in the database
  - Added `collectSalesTax`, `taxMode`, and `stripeTaxRateId` to `newUserGroupForm()` so saved values are correctly restored on reload
  - Files modified: `client/src/app/components/rdio-scanner/admin/admin.service.ts`

- **Billing: Apply Tax Rate to Existing Subscribers fails with Stripe error `invalid_request_error`**
  - Stripe rejects adding manual tax rates (`DefaultTaxRates`) to a subscription that already has `automatic_tax[enabled]=true` — the two modes are mutually exclusive
  - The apply-tax-rate handler now disables `AutomaticTax` on the subscription at the same time as setting `DefaultTaxRates`, resolving the conflict in a single Stripe API call
  - Files modified: `server/api.go`

---

## Version 7.0 Beta 9.7.11 - Released Mar 4, 2026

### New Features

- **Billing: Flexible tax collection — Automatic or Fixed Rate per User Group**
  - The previous `Collect Sales Tax` checkbox (which enabled Stripe Automatic Tax and required customers to enter their billing address at checkout) has been replaced with a **Tax Collection Mode** dropdown per User Group
  - Three modes available:
    - **None** — No tax collected (default)
    - **Automatic** — Stripe Automatic Tax; calculates tax based on customer billing address entered at checkout. Requires origin address configured in Stripe Tax dashboard settings
    - **Fixed Rate** — Apply a specific Stripe Tax Rate ID (e.g. `txr_xxx`) at a fixed percentage. No customer address required at checkout
  - Existing groups that had `Collect Sales Tax` enabled are automatically migrated to **Automatic** mode — no data loss, changeable at any time
  - For Fixed Rate mode: a **"Apply Tax Rate to Existing Subscribers"** button appears when editing a group, allowing admins to push the tax rate to all current active Stripe subscriptions in one click. Tax is applied on the next invoice cycle, not retroactively
  - New API endpoint: `POST /api/admin/groups/apply-tax-rate`
  - Files modified: `server/user_group.go`, `server/migrations.go`, `server/database.go`, `server/postgresql.go`, `server/admin.go`, `server/api.go`, `server/main.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/user-groups/user-groups.component.ts`, `client/src/app/components/rdio-scanner/admin/config/user-groups/user-groups.component.html`

---

## Version 7.0 Beta 9.7.7 - Released Mar 3, 2026

### Bug Fixes

- **Web: P25 talker aliases not showing — radio ID displayed instead of alias name**
  - The web client resolved unit labels exclusively from the admin-configured static unit table (`systemData.units`), which contains manually entered radio IDs. P25 talker aliases are *dynamic* — they are broadcast by the radio at transmission time and arrive embedded in the call metadata (`sources[].tag`). The static table never has them, so the web always fell back to the raw radio ID
  - Server-side: added `Label` field to `CallUnit` struct; all three call-upload parsers (`sources`, `units`, `srcList`) now populate `unit.Label` directly when a `tag`/`label` field is present
  - Server-side: `call.MarshalJSON` now includes `"tag"` in each source entry when a label is set, so the alias travels with the call to the web client
  - Database: added `label` column to the `callUnits` table (migration `20260303000000-callunits-label`); labels are now persisted on write and loaded on read so historical/search calls also display the correct alias
  - Web client: `updateDisplay()` in `main.component.ts` now checks `source.tag` first; falls back to the static unit table lookup only when no inline alias exists
  - Also removed a leftover `console.log('here', ...)` debug statement from the same function
  - Closes [#111](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/111)
  - Files modified: `server/call.go`, `server/parsers.go`, `server/migrations.go`, `server/database.go`, `client/src/app/components/rdio-scanner/main/main.component.ts`

- **Whisper API: GPT transcribe models fail with `response_format 'verbose_json' is not compatible`**
  - `gpt-4o-transcribe` and `gpt-4o-mini-transcribe` only accept `response_format: "json"` or `"text"` — sending `"verbose_json"` (used by `whisper-1` and local Whisper servers for segment timestamps) causes HTTP 400
  - Added `isGPTTranscribeModel()` helper that detects GPT transcribe model names; those requests now use `response_format: "json"` and omit `timestamp_granularities[]` (also unsupported by these models)
  - Response parsing is now branched: GPT transcribe models parse the simple `{"text":"..."}` response; all other models continue parsing the full `verbose_json` structure with segments, language, and duration
  - Closes [#114](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/114)
  - Files modified: `server/transcription_whisper_api.go`

- **Admin: API key cell is truncated and read-only**
  - The API key column displayed keys in a `<code>` element capped at `max-width: 220px` with `text-overflow: ellipsis`, cutting off the key visually with no way to see the full value or edit it
  - Replaced the static `<code>` display with a proper `mat-form-field` text input bound to `formControlName="key"` — the key is now fully visible, editable, selectable, and copyable
  - Input uses `type="password"` when masked and `type="text"` when revealed (show/hide button unchanged); the clipboard copy button remains as a convenience
  - Closes [#115](https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/115)
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.html`, `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.scss`

- **AssemblyAI: `speech_models` is now required — re-added with `universal-2` default**
  - AssemblyAI's API now returns HTTP 400 with *"speech_models must be a non-empty list"* when the field is omitted entirely (the behavior introduced in 9.7.4 of not sending it at all)
  - Re-added `speech_models` as a required field sent on every transcription request, defaulting to `"universal-2"` when no model is configured
  - Restored the configurable **Speech Model** field in Admin → Options → Transcription (AssemblyAI section) with autocomplete for `universal-2` and `universal-3-pro`
  - Files modified: `server/transcription_assemblyai.go`, `server/transcription_provider.go`, `server/options.go`, `server/transcription_queue.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

- **System Health Alerts: Master toggle not persisting across restarts/saves**
  - `systemHealthAlertsEnabled` (the master on/off toggle) was missing from `Options.FromMap`, so every time any admin settings were saved the full options write would silently reset it back to `true` (the default), ignoring whatever was stored in the database
  - The three individual toggles (`transcriptionFailureAlertsEnabled`, `toneDetectionAlertsEnabled`, `noAudioAlertsEnabled`) were already correctly handled and were not affected
  - Files modified: `server/options.go`

- **Transcription debug log: provider-aware logging**
  - The error debug log always showed `apiURL=<WhisperAPIURL>` regardless of which transcription provider was in use, causing misleading log lines like `apiURL=http://localhost:8000` when the actual failing provider was AssemblyAI
  - The connection error hint also always said "Check if Whisper API server is overloaded" even for AssemblyAI/Azure/Google failures
  - Log lines now include `provider=<name>` and only show `apiURL` for Whisper API; connection error hints are provider-aware
  - Files modified: `server/transcription_queue.go`

---

## Version 7.0 Beta 9.7.5 - Released Mar 2, 2026

### New Features

- **TonesToActive Per-Channel & Per-Tone-Set Downstream Forwarding**
  - Added per-channel TonesToActive forwarding to the talkgroup configuration: each talkgroup can now independently enable forwarding of tone alerts to a TonesToActive server with its own destination URL and API key
  - Added per-tone-set forwarding controls inside each tone set definition, allowing fine-grained control over which specific tone sets trigger a downstream forward
  - When a tone alert fires, `alert_engine.go` now calls `dispatchToneDownstreams` which checks both channel-level and tone-set-level forwarding settings and sends the tone set name, transcript, and raw audio to the configured TonesToActive endpoint
  - New `tone_downstream.go` handles all dispatch logic including HTTP multipart POST to the TonesToActive `/api/tone-alert` endpoint with the `X-API-Key` header
  - Database migration adds `toneDownstreamEnabled`, `toneDownstreamURL`, and `toneDownstreamAPIKey` columns to the `talkgroups` table (PostgreSQL and SQLite, backward compatible with `DEFAULT` values)
  - Admin UI: talkgroup editor now shows a "Forward to TonesToActive" section (channel-level) when tone detection is enabled, and a per-tone-set forwarding panel inside each tone set row
  - Files modified: `server/talkgroup.go`, `server/tone_detector.go`, `server/alert_engine.go`, `server/migrations.go`, `server/postgresql.go`, `server/system.go`, `server/tone_downstream.go` (new), `server/options.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/config.component.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html`, `client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.ts`

### Other Changes

- **`.gitignore`**: Added `TonesToActive/` to exclude the TonesToActive sidecar project from the main repo (managed independently)

---

## Version 7.0 Beta 9.7.4 - Released Mar 1, 2026

### Bug Fixes

- **AssemblyAI: Remove speech model field entirely — revert to API default**
  - Removed the configurable speech model feature introduced in 9.7.0 due to ongoing AssemblyAI API instability around the `speech_models` parameter
  - The server no longer sends any `speech_models` field in transcription requests; AssemblyAI will use its own default model automatically (the same behavior as before 9.7.0)
  - Removed the Speech Model input from the admin options page and all supporting backend code
  - Files modified: `server/transcription_assemblyai.go`, `server/transcription_queue.go`, `server/options.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

---

## Version 7.0 Beta 9.7.3 - Released Mar 1, 2026

### Bug Fixes

- **AssemblyAI: Gracefully handle stale/unrecognized speech model names**
  - If a user had an old model value (e.g. `best`, `nano`, `slam-1-5`) saved in their config from before the AssemblyAI API change, the server would send it as `["best"]` which the API rejects with HTTP 400
  - Added a whitelist check: only `universal-3-pro` and `universal-2` are sent; any other stored value is silently ignored and the API default is used instead, with a warning logged
  - **Action required for affected users:** Go to Admin → Options → Transcription → AssemblyAI Speech Model and set it to `universal-2` or `universal-3-pro` (or leave it blank)
  - Files modified: `server/transcription_assemblyai.go`

---

## Version 7.0 Beta 9.7.2 - Released Mar 1, 2026

### Bug Fixes

- **AssemblyAI: `speech_models` must be sent as an array**
  - AssemblyAI's API requires `speech_models` to be a JSON array (e.g. `["universal-3-pro"]`), not a plain string — sending a string caused HTTP 400: *"speech_models must be a non-empty list containing one or more of: universal-3-pro, universal-2"*
  - Updated the Go request body to wrap the configured model in a `[]string{}` slice
  - Updated the admin UI autocomplete to show the correct current model names: `universal-3-pro` and `universal-2`
  - Files modified: `server/transcription_assemblyai.go`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

---

## Version 7.0 Beta 9.7.1 - Released Mar 1, 2026

### Bug Fixes

- **AssemblyAI: Fix deprecated `speech_model` API field**
  - AssemblyAI renamed the transcript request field from `speech_model` to `speech_models` (plural) in their current API, causing all transcription jobs to fail with HTTP 400
  - Updated the request body to use `speech_models` per AssemblyAI's current documentation
  - Files modified: `server/transcription_assemblyai.go`

---

## Version 7.0 Beta 9.7.0 - Released Mar 1, 2026

### New Features

- **AssemblyAI: Configurable Speech Model**
  - Added a **Speech Model** input field in the admin options page under the AssemblyAI transcription provider settings
  - Allows selecting or typing any AssemblyAI model name (e.g. `best`, `nano`, `slam-1-5`) without needing a server update when AssemblyAI changes their available models
  - Ships with an autocomplete dropdown listing the three most common models for quick selection; free-text entry supports any future model names
  - Leaving the field blank continues to use AssemblyAI's API default
  - Files modified: `server/options.go`, `server/transcription_assemblyai.go`, `server/transcription_queue.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

---

> ⚠️ **Beta / Work in Progress** — Features in this release are actively being developed and refined. Some functionality may be incomplete or subject to change.

### New Features

- **Stats Dashboard: Today's Incident Summary panel** *(WIP)*
  - New collapsible incident summary panel on the Stats tab, powered by real-time keyword analysis of call transcripts
  - Six parent categories, each color-coded with emoji identifiers: 🔥 Fire, ☣️ Hazmat, 🚑 Medical / EMS, 🚔 Crime, 🚗 Traffic, ⚠️ Disturbance
  - Click any category row to expand a sub-breakdown (e.g. Fire → Structure Fire, Brush/Wildland, Vehicle Fire, Fire Alarm; Traffic → MVA/Crash, Traffic Stop/Plate, Road Hazard)
  - Inline proportional bar charts for both parent categories and sub-categories
  - Fully respects the system filter dropdown — all counts reflect the selected system (or all systems)
  - Panel is positioned at the top of the Stats tab, directly under the system filter, for immediate visibility
  - Only categories with at least one matching call today are displayed
  - Files modified: `server/api.go`, `client/src/app/components/rdio-scanner/alerts/alerts.component.ts`, `client/src/app/components/rdio-scanner/alerts/alerts.component.html`, `client/src/app/components/rdio-scanner/alerts/alerts.component.scss`

- **Stats Dashboard: Calls per Minute and Calls per Hour counters**
  - Replaced the previous "Calls / 5 min" counter with two more meaningful live counters: **Calls / Min** (calls in the last 60 seconds) and **Calls / Hour** (calls in the last 60 minutes)
  - Backend `StatsHandler` now returns `callsLastMinute` and `callsLastHour` fields
  - Files modified: `server/api.go`, `client/src/app/components/rdio-scanner/alerts/alerts.component.ts`, `client/src/app/components/rdio-scanner/alerts/alerts.component.html`, `client/src/app/components/rdio-scanner/alerts/alerts.component.scss`

### Improvements

- **Stats Dashboard: Incident Summary repositioned to top**
  - Moved the 📋 Today's Incident Summary panel to appear immediately below the system filter bar, making high-level incident categories the first thing visible when opening the Stats tab
  - Files modified: `client/src/app/components/rdio-scanner/alerts/alerts.component.html`

- **Stats Dashboard: Emoji icons throughout Incident Summary**
  - Replaced Material icons with native emojis for category icons and expand/collapse chevrons (▲/▼), improving visual clarity and reducing dependency on icon font rendering
  - Files modified: `client/src/app/components/rdio-scanner/alerts/alerts.component.ts`, `client/src/app/components/rdio-scanner/alerts/alerts.component.html`, `client/src/app/components/rdio-scanner/alerts/alerts.component.scss`

---

## Version 7.0 Beta 9.6.8 - Released Feb 27, 2026

### Bug Fixes

- **System Health Alerts: No-audio and health alerts not delivered to all devices**
  - `SendSystemAlertNotification` was collecting all registered device tokens but then sending every token — regardless of platform — in a single batch hardcoded as `"android"`. iOS devices received a payload formatted for Android, which the relay server / FCM silently dropped, so only Android devices ever received system health alerts
  - Fixed by mirroring the same per-platform grouping logic used by the regular tone/talkgroup alert path: device tokens are now grouped by their stored `platform` field (`"ios"` / `"android"`), a separate batch is dispatched for each platform, iOS sound names have the file extension stripped as required by APNs, and each batch fires in its own goroutine with a 200 ms stagger to avoid relay-server rate limiting
  - Admins signed into the same account on multiple devices (mixed iOS and Android) will now receive system health and no-audio alerts on all devices, consistent with tone/talkgroup alerts
  - Files modified: `server/system_alert.go`

## Version 7.0 Beta 9.6.7 - Released Feb 27, 2026

### Bug Fixes

- **Admin — Logs: HTTP 417 caused by corrupt timestamp values in the logs table**
  - The real cause of the persistent 417 error was identified as corrupt log rows where the `timestamp` column was stored in the wrong unit (microseconds or nanoseconds instead of milliseconds). When those rows were converted via `time.UnixMilli()` they produced years far beyond 9999 (e.g. year ~58,000), which caused `time.Time.MarshalJSON` to return an error. That error propagated from `json.Marshal` in the handler, which responded with HTTP 417
  - Fixed with two layers of protection:
    1. **SQL filter** — a `AND "timestamp" > 0 AND "timestamp" < 253402300800000` clause is now always added to the search query, preventing out-of-range rows from being fetched at all
    2. **Go guard** — after `time.UnixMilli` conversion, a year-range check (`year < 1 || year > 9999`) skips any row that still somehow slips through rather than aborting the entire response
  - Corrupt rows are left in place but silently excluded; they can be permanently removed with `DELETE FROM logs WHERE timestamp <= 0 OR timestamp >= 253402300800000`
  - Files modified: `server/log.go`

## Version 7.0 Beta 9.6.6 - Released Feb 27, 2026

### Improvements

- **Transcription: Configurable OpenAI-compatible model**
  - The `whisper-api` transcription provider previously hardcoded the model name `whisper-1` in every request, making it impossible to use newer or alternative models without rebuilding the server
  - Added a `whisperAPIModel` field to `TranscriptionConfig`. The model defaults to `whisper-1` when left blank so existing configurations are unaffected
  - The admin UI **Transcription → Model** field is now a free-text input with autocomplete suggestions grouped by provider:
    - **OpenAI Cloud** (`api.openai.com`): `whisper-1`, `gpt-4o-transcribe`, `gpt-4o-mini-transcribe`
    - **Groq Cloud** (`api.groq.com/openai`): `whisper-large-v3`, `whisper-large-v3-turbo`, `distil-whisper-large-v3-en`
    - Any other model name can be typed freely for self-hosted or third-party OpenAI-compatible endpoints
  - Files modified: `server/options.go`, `server/transcription_whisper_api.go`, `server/transcription_queue.go`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`, `client/src/app/shared/material/material.module.ts`

- **Admin — Options: External Management API section**
  - Added a new **External Management API** section at the bottom of the Options tab allowing server owners to enable/disable the inbound webhook API, manage the API key, and test connectivity without exposing internal Central Management pairing details
  - The API key field supports visibility toggle and one-click cryptographic key generation (`window.crypto.getRandomValues`, 256-bit hex)
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.ts`

### Bug Fixes

- **Admin — Options: Generated External Management API key now visible immediately**
  - After clicking "Generate", the key field stayed in `type="password"` mode so the new value was invisible
  - The field now switches to visible mode automatically on generation; the eye-icon toggle lets the user re-hide it afterwards
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.ts`

- **Admin — API Keys / Options: Icon button hover circle now correctly centred**
  - Material MDC icon buttons have a `--mdc-icon-button-state-layer-size` CSS variable (default 40 px) that controls the hover ripple circle independently of the element's `width`/`height`. When only `width`/`height` were overridden the visible button shrank but the hover target stayed 40 px, causing the hover highlight to appear off-centre
  - Fixed by setting `--mdc-icon-button-state-layer-size` to match the actual button size so the ripple is centred correctly
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.scss`

- **Admin — System Health: Removed obsolete "Multiplier" help text**
  - The settings description panel still referenced the adaptive-threshold multiplier formula (`threshold = max(base threshold, historical average × multiplier)`) which is no longer used
  - Removed the entire multiplier help block from the UI
  - Files modified: `client/src/app/components/rdio-scanner/admin/system-health/system-health.component.html`

- **Admin — Logs: Log viewer no longer returns 417 on large log tables (Issue #112)**
  - The logs search handler was performing three sequential full-table scans before returning any data: `SELECT MIN(timestamp)`, `SELECT MAX(timestamp)`, and `SELECT COUNT(*)`. On tables with millions of rows and no index these queries timed out, causing `Logs.Search` to return an error and the handler to respond with HTTP 417
  - Added a `CREATE INDEX CONCURRENTLY "logs_timestamp_idx" ON "logs" ("timestamp" DESC)` migration that runs on startup. The index is built without holding a write lock on the logs table so the server stays fully responsive during the build. A `pg_indexes` existence check makes the migration a no-op on subsequent startups
  - Rewrote `Logs.Search` to mirror the calls search pattern: the three expensive pre-queries are eliminated entirely, a 30-second `context.WithTimeout` is applied to the main query, and `limit+1` row fetching is used to detect `HasMore` without a `COUNT(*)`
  - When no date filter is selected and sort order is descending (newest-first), a 24-hour default lookback is applied automatically so the query uses the new index instead of scanning the entire table — exactly the same optimisation already applied to the calls search
  - `LogsSearchResults.Count` is now computed as `offset + returned rows (+1 if HasMore)` so the admin UI paginator continues to show a next-page button correctly without the real total
  - Files modified: `server/log.go`, `server/migrations.go`, `server/database.go`, `server/postgresql.go`

- **Admin — System Health: `noAudioAlertsEnabled` reset to `true` after any config save**
  - When the admin saved any configuration change the backend called `Systems.FromMap(v)` which defaults `NoAudioAlertsEnabled` to `true` when the key is absent from the payload. Standard config-editor payloads (talkgroup edits, etc.) do not include the System Health tab fields, so every save silently overwrote a user's "disabled" setting back to enabled
  - Fixed by preserving the existing per-system `noAudioAlertsEnabled` and `noAudioThresholdMinutes` values from the database before calling `FromMap`, and writing them back into the parsed map for any system whose payload omits those keys
  - Files modified: `server/admin.go`

### Improvements

- **Admin — Logs: Keyword search and improved time display**
  - Added a "Search messages" text field to the logs filter bar; typing a keyword (e.g. `failed`, `tone detection`, a system name) filters results server-side using a case-insensitive substring match (`ILIKE`) on the message column. SQL wildcard characters in the search term are escaped so they are treated as literals
  - Keyword search is applied after the timestamp index narrows the scan to the active date window, so performance is not impacted
  - Time column now shows seconds (`HH:mm:ss`) instead of just hours and minutes, making it practical to correlate rapid sequences of events
  - Search field submits on `Enter` or field blur and is cleared by the existing Reset button
  - Files modified: `server/log.go`, `central-management/frontend/src/app/components/rdio-scanner/admin/admin.service.ts`, `central-management/frontend/src/app/components/rdio-scanner/admin/logs/logs.component.ts`, `central-management/frontend/src/app/components/rdio-scanner/admin/logs/logs.component.html`

## Version 7.0 Beta 9.6.5 - Released Feb 24, 2026

### Bug Fixes

- **Mobile Login Screen: Header/logo no longer cut off on iOS mobile browsers (Issue #109)**
  - The `<meta name="viewport">` tag was missing `viewport-fit=cover`, preventing `env(safe-area-inset-top)` from working
  - `mat-sidenav-content` uses `align-items: center` for the main scanner UI; the auth-screen component was treated as a centered flex child, so when the visible viewport was smaller than `100vh` (browser chrome eating into it), the top of the card was clipped above the scroll origin and unreachable
  - Fixed by adding `align-self: flex-start` to the auth-screen `:host` so it anchors to the top of the container instead of being vertically centered
  - Added `padding-top: calc(40px + env(safe-area-inset-top, 0px))` to clear the iOS notch and status bar on both desktop and the `@media (max-width: 480px)` breakpoint
  - Added `min-height: 100dvh` alongside `100vh` to use the dynamic viewport height on modern browsers
  - Files modified: `client/src/index.html`, `client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.scss`

- **Mobile Login Screen: Auth card is now correctly centered horizontally**
  - The card was visually shifted slightly to the right due to flex centering being susceptible to scrollbar gutters and Angular Material's dynamic margin injection on `mat-sidenav-content`
  - Replaced flex-based centering with `margin: 0 auto` directly on `.auth-container` (the classic block-level auto-margin technique), which is immune to parent flex container behavior
  - Changed `.auth-screen` from `display: flex` to `display: block` since centering is now handled by the container's own margin
  - Files modified: `client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.scss`

- **Sign-Up: "View Available Channels" count now shows total talkgroups, not number of systems**
  - The button label showed `availableChannels.length` which counted the number of *systems* in the response, not the individual talkgroups within them
  - Added `getTotalChannelCount()` method that sums `system.talkgroups.length` across all systems
  - Files modified: `client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.ts`, `client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.html`

- **Admin — Systems: Manual drag-and-drop sorting restored (Issue #110)**
  - The systems overview table lost `cdkDropList`/`cdkDrag` support during the Beta 9.6 rewrite; the `order` field still existed on each system's `FormGroup` but there was no UI to change it
  - Restored a `drag_indicator` handle column, `cdkDropList` on the table, `cdkDrag` on each row, and a `dropSystem()` method that mirrors the existing `dropTalkgroup`/`dropSite` pattern: moves the item in the displayed array, rewrites each system's `order` field (1-based), and marks the form dirty
  - Drag is automatically disabled when a search filter is active (`[cdkDropListDisabled]="!!systemsSearchTerm"`) since reordering a filtered subset would produce incorrect order values for hidden rows; a tooltip "Clear search to reorder" is shown instead
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.html`, `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.scss`

- **Admin — Talkgroups: Delete now removes the correct talkgroup; Select All checkboxes now render correctly**
  - **Delete bug**: The inline delete button used `let i = index` (positional index in `filteredTalkgroups`) and passed it to `arr.removeAt(i)` on the full `FormArray`. When a search filter is active, `filteredTalkgroups[i]` and `talkgroups[i]` are different items — the delete always acted on the first item in the *full* sorted list (the "top one"), not the clicked row
  - **Select All visual bug**: `isTalkgroupSelected(i)` and `toggleTalkgroupSelection(i)` also relied on the same potentially wrong positional index `i`, causing individual row checkboxes to appear unchecked even though `allTalkgroupsSelected` reported true
  - Fixed by eliminating all positional-index usage in the select and actions columns; the HTML now passes the `FormGroup` object reference (`tg`) directly; TypeScript methods (`isTalkgroupSelected`, `toggleTalkgroupSelection`, `removeTalkgroup`, `blacklistTalkgroup`) perform reference-based lookups using `talkgroups.indexOf(tg)` and `arr.controls.indexOf(tg)`, which are immune to filtered-index drift
  - `allTalkgroupsSelected` now checks whether all *currently visible* (filtered) talkgroups are selected, making the header checkbox reflect the filtered view correctly
  - `selectAllTalkgroups()` now selects only the currently visible (filtered) talkgroups
  - Removed the now-unnecessary `_fullTalkgroupIdx` private helper
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.html`

## Version 7.0 Beta 9.6.4 - Released Feb 23, 2026

### Bug Fixes

- **Auto-Update Linux: Server now restarts automatically after update**
  - Previously the server would download, replace the binary, and shut down gracefully but never come back up — requiring a manual restart
  - Root cause: the new binary was spawned immediately while the old process was still holding the port; the new process tried to bind port 3000, failed, and exited silently before the old process finished shutting down
  - Fixed by spawning the new binary via `sh -c "sleep 5 && exec <path>"` — the 5-second shell delay gives the current process time to complete graceful shutdown and release the port before the new binary attempts to bind it
  - Works whether running directly in a terminal, under `nohup`, or managed by systemd

- **Auto-Update Windows: Switched from PowerShell script to cmd.exe batch script**
  - PowerShell execution policy (`Restricted`) at the machine/Group Policy level blocked the `.ps1` script even with `-ExecutionPolicy Bypass`, causing the update to silently do nothing after backing up the binary
  - Replaced with a `.cmd` batch script executed via `cmd.exe` — batch scripts have no execution policy restrictions and run on any Windows machine regardless of PowerShell configuration
  - Full update log written to `thinline-update.log` in the install directory for diagnosing any future issues

- **Auto-Update Unix: New binary now has correct executable permissions after update**
  - On systems where `/tmp` is a separate mount (tmpfs), permissions could be lost during the binary move
  - Fixed by re-applying `chmod 0755` to the binary after it is moved to its final location

- **Auto-Update: Check interval changed from 12 hours / 5 min delay to 30 min / 30 sec delay**
  - First update check now runs 30 seconds after startup (was 5 minutes)
  - Subsequent checks run every 30 minutes (was every 12 hours)

### Bug Fixes

- **Auto-Update Windows: Critical fix — binary swap now fully handled by PowerShell script**
  - Previous behaviour: the Go process renamed the current `.exe` to `.bak` *before* launching the PowerShell script. If the script failed to start for any reason (permissions, PowerShell policy, AV, etc.) the server was left with no executable and could not restart
  - Root cause 1: all file operations (backup + swap) were done inside the Go process before `os.Exit(0)`, meaning a script-launch failure left the install directory in a broken state
  - Root cause 2: `Write-Host` on a detached/hidden process with no console could silently crash PowerShell before it did anything, and no log file meant zero visibility into what went wrong
  - Fix: the Go process now only downloads, extracts, writes the script, and exits. **All file operations** (rename old exe → `.bak`, move new binary → `.exe`, start new server) are performed by the PowerShell script after the process has exited and released the file lock
  - If the PowerShell script fails to launch, the old binary is completely untouched — the server keeps running normally
  - Added `thinline-update.log` written to the install directory with timestamped entries for every step, so failures are fully diagnosable
  - Script now uses `Add-Content` to log file instead of `Write-Host` (detached processes have no console)
  - Added `-WindowStyle Hidden` to PowerShell invocation to suppress any console window flash

## Version 7.0 Beta 9.6.3 - Released TBD

### Bug Fixes

- **Admin — API Keys: New key row renders immediately on click**
  - Clicking "New API Key" now instantly shows the blank input row without requiring the user to navigate away and back first
  - Root cause was three compounding issues: the parent `config.component` uses `ChangeDetectionStrategy.OnPush`; the `apikeys` getter was returning the same mutated array reference so `mat-table` saw no change; and no `trackBy` function meant the table reused existing DOM rows with stale data
  - Fixed by spreading into a new array in the getter (`[...controls].sort(...)`), switching from `detectChanges()` to `markForCheck()` to propagate up through the OnPush ancestor, and adding `[trackBy]="trackByKey"` on the `mat-table` so rows are identified by their unique API key UUID
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.ts`, `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.html`

### Testing Notes

- **Auto-Update — Beta 9.6.3 is the first release that can self-update**
  - Servers running Beta 9.6.2 with `auto_update = true` in `thinline-radio.ini` will automatically detect and download this release within 12 hours of it being published
  - To test immediately without waiting: `POST /api/admin/update/apply` from the admin API (requires admin token)
  - After update: server restarts gracefully — on Linux/macOS systemd picks it back up automatically; on Windows the PowerShell script relaunches the new `.exe`
  - Old binary is preserved as `thinline-radio.bak` in the install directory as a rollback option

## Version 7.0 Beta 9.6.2 - Released TBD

### New Features

- **Auto-Update Support**
  - Server can now automatically check GitHub Releases for new versions and apply updates without manual intervention
  - On Unix platforms (Linux, macOS, BSD, Solaris): new binary is atomically swapped in place via `os.Rename()` and the server restarts gracefully via `SIGTERM` — systemd/process managers pick it up automatically
  - On Windows: a detached PowerShell script handles the binary swap after the process exits, then relaunches the server
  - Background check runs 5 minutes after startup, then every 12 hours thereafter
  - Controlled by a new ini setting: `auto_update = true/false` (default: `false`)
  - Even with `auto_update = false`, manual update check and apply are available via the admin API:
    - `GET  /api/admin/update/check` — returns current version, latest version, and whether an update is available
    - `POST /api/admin/update/apply` — downloads and applies the update immediately, server restarts after responding
  - Current binary is backed up as `thinline-radio.bak` before replacement for safety
  - Files added: `server/updater.go`, `server/updater_unix.go`, `server/updater_windows.go`
  - Files modified: `server/config.go`, `server/controller.go`, `server/admin.go`, `server/main.go`, `server/thinline-radio.ini.template`

### Enhancements

- **Complete Admin Panel UI/UX Overhaul**
  - New sticky dark-themed header with ThinLine Radio logo, brand name, server version badge, and admin console indicator
  - Tab-based top navigation replacing the previous single-page accordion layout (Config, Logs, System Health, Tools)
  - Logout button relocated to the header for persistent, accessible logout regardless of active tab
  - Applied `admin-dark-theme` class globally to the admin wrapper for consistent dark styling
  - Redesigned login page with modern card layout, animated blocked state with countdown timer for failed attempts
  - Files modified: `client/src/app/pages/rdio-scanner/admin/admin.component.html`, `client/src/app/pages/rdio-scanner/admin/admin.component.scss`, `client/src/app/components/rdio-scanner/admin/admin.component.html`, `client/src/app/components/rdio-scanner/admin/admin.component.ts`, `client/src/app/components/rdio-scanner/admin/admin.component.scss`, `client/src/app/components/rdio-scanner/admin/login/login.component.html`, `client/src/app/components/rdio-scanner/admin/login/login.component.scss`

- **Config Section — Sidebar Navigation**
  - Replaced `mat-accordion` expansion panels with a persistent left sidebar navigation listing all configuration sections
  - Active section highlighted with red left-border indicator matching the brand accent colour
  - Error indicators (⚠) shown inline on sidebar items when a section has invalid form fields
  - Save and Reset buttons anchored to the bottom of the sidebar, always accessible without scrolling
  - Loading spinner shown while configuration is fetched and form is built, preventing blank-state flash
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/config.component.ts`, `client/src/app/components/rdio-scanner/admin/config/config.component.html`, `client/src/app/components/rdio-scanner/admin/config/config.component.scss`

- **Config Performance Improvements**
  - Parallelized `getConfig` and `loadAlerts` API calls using `Promise.all`
  - Deferred form initialization with `setTimeout(0)` so the loading spinner renders before the heavy form-build blocks the UI thread
  - Prevented redundant form rebuilds triggered by WebSocket updates on a pristine form within 500ms of last reset
  - Deduplicated concurrent `getConfig` calls using a shared `_configPromise` — multiple callers share a single in-flight request
  - Cached static `Alerts` data in `localStorage` to avoid repeated network requests on every load
  - Removed unused `loadAlerts()` calls from `ngOnInit` and the service constructor
  - Files modified: `client/src/app/components/rdio-scanner/admin/admin.service.ts`, `client/src/app/components/rdio-scanner/admin/config/config.component.ts`

- **Systems Section — New Sidebar Architecture**
  - Systems expand in the Config sidebar to list every configured system individually
  - Clicking a system in the sidebar navigates to a full-page detail view for that system
  - Systems overview page displays all systems in a sortable, drag-and-drop `mat-table` with columns for ID, label, type, talkgroup count, site count, and an edit button
  - System detail view uses a settings grid for core system properties, with separate `mat-table`s for Talkgroups, Sites, and Units — all visible without expansion
  - Talkgroups table supports inline editing, bulk group/tag assignment, drag-and-drop reordering, group chips, and tag labels
  - Sites and Units tables support inline editing and drag-and-drop reordering
  - Removed all pagination from systems, talkgroups, sites, and units — all records load at once
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.html`, `client/src/app/components/rdio-scanner/admin/config/systems/systems.component.scss`, `client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts`, `client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.html`, `client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.scss`

- **Users Section — Table Layout**
  - Replaced `mat-accordion` expansion panels with a `mat-table` showing all user details inline
  - Columns: avatar (initials), username/email, group, status, PIN, last login, and actions menu
  - Clicking a row expands an inline edit form for that user below the row; all other rows remain visible
  - Actions menu (⋮) provides Transfer, Reset Password, Test Push, Resend Verification, and Delete
  - Sortable columns via `mat-sort-header`
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/users/users.component.ts`, `client/src/app/components/rdio-scanner/admin/config/users/users.component.html`, `client/src/app/components/rdio-scanner/admin/config/users/users.component.scss`

- **API Keys Section — Table Layout**
  - Replaced `mat-accordion` expansion panels with a `mat-table` showing all key data inline
  - Columns: drag handle, status chip (toggleable active/disabled), name (inline editable), masked API key with show/hide toggle and copy button, systems access badge, and delete
  - Drag-and-drop reordering preserves key visibility state
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.ts`, `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.html`, `client/src/app/components/rdio-scanner/admin/config/apikeys/apikeys.component.scss`

- **Groups Section — Table Layout**
  - Replaced `mat-accordion` expansion panels with a `mat-table` showing all groups inline
  - Columns: drag handle, group label (inline editable), usage chip (unused/in-use), ID, and delete
  - Drag-and-drop reordering
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/groups/groups.component.ts`, `client/src/app/components/rdio-scanner/admin/config/groups/groups.component.html`, `client/src/app/components/rdio-scanner/admin/config/groups/groups.component.scss`

- **Tags Section — Table Layout**
  - Replaced `mat-accordion` expansion panels with a `mat-table` showing all tags inline
  - Columns: drag handle, colour swatch (with live preview in select trigger), label (inline editable), usage chip, and delete
  - Inline `⚠ Required` placeholder replaces separate error message to prevent row height shift
  - Drag-and-drop reordering
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/tags/tags.component.ts`, `client/src/app/components/rdio-scanner/admin/config/tags/tags.component.html`, `client/src/app/components/rdio-scanner/admin/config/tags/tags.component.scss`

- **Keyword Lists Section — Card Layout**
  - Replaced `mat-accordion` expansion panels with a card-based layout
  - Each card shows the list name, keyword count badge, optional description, and a preview of the first 12 keywords as chips with a "+N more" indicator
  - Clicking Edit expands the card in-place with an inline keyword input field — press Enter or click Add to add keywords without a browser `prompt()` dialog
  - Import from file (`.txt` or `.json`) remains available in edit mode
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/keyword-lists/keyword-lists.component.ts`, `client/src/app/components/rdio-scanner/admin/config/keyword-lists/keyword-lists.component.html`, `client/src/app/components/rdio-scanner/admin/config/keyword-lists/keyword-lists.component.scss`

- **Tools Section — Sidebar Navigation**
  - Replaced `mat-accordion` expansion panels with a left sidebar navigation identical in layout to the Config section
  - 8 tools listed: Import Talkgroups, Import Units, Radio Reference, Admin Password, Import/Export Config, Config Sync, Stripe Customer Sync, Purge Data
  - Section header shows icon, tool name, and a short description on tool selection
  - Responsive: collapses to a compact horizontal icon row on screens ≤ 600 px
  - Files modified: `client/src/app/components/rdio-scanner/admin/tools/tools.component.ts`, `client/src/app/components/rdio-scanner/admin/tools/tools.component.html`, `client/src/app/components/rdio-scanner/admin/tools/tools.component.scss`

- **Docker environment awareness**
  - `dirwatch` configuration section is automatically hidden when the application is running inside a Docker container
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/config.component.ts`

- **`central-management/` added to `.gitignore`**
  - Central management folder excluded from the main repository tracking
  - Files modified: `.gitignore`

### Bug Fixes

- **"Invalid Date" shown for Registered and Last Login in Users table**
  - Dates were being read from a parent `FormArray` which stored them in a non-parseable format rather than RFC 3339 strings from the API
  - Fixed by always calling `loadUsers(true)` on `ngOnInit` to force a fresh API fetch with properly formatted date strings
  - Hardened `formatDate()` to check `isNaN(date.getTime())` and years before 1970 (Go zero-time), returning `'Never'` instead of `'Invalid Date'`
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/users/users.component.ts`

- **Dark theme — hardcoded light colours overriding admin dark theme**
  - Systematically identified and replaced hardcoded light-theme `background-color`, `color`, and `border` values across 13+ files
  - Affected components: User Registration, Password, Config Sync, Options, Users, System, System Health, Radio Reference Import, Stripe Sync, Purge Data, User Groups, Keyword Lists
  - Inline styles updated to dark-theme compatible values; SCSS files rewritten with dark backgrounds and lighter text colours
  - Files modified: `user-registration.component.html`, `user-registration.component.scss`, `password.component.html`, `config-sync.component.html`, `options.component.html`, `users.component.scss`, `system.component.html`, `system-health.component.html`, `system-health.component.scss`, `radio-reference-import.component.html`, `radio-reference-import.component.scss`, `stripe-sync.component.scss`, `purge-data.component.scss`, `user-groups.component.scss`

- **`login.component.scss` — `color: #555` invisible on dark background**
  - `.wait-text` colour changed from `#555` to `#999` for readability on the dark login card
  - Files modified: `client/src/app/components/rdio-scanner/admin/login/login.component.scss`

- **Tags table — text not vertically centred, required error shifting row height**
  - Wrapped `mat-cell` content in `<div class="cell-content">` with `display: flex; align-items: center` for consistent vertical alignment
  - Removed `<mat-error>` from the label field; replaced with a dynamic `placeholder="⚠ Required"` shown only when the field is touched and invalid, eliminating the subscript space reservation that caused the row shift
  - Added `::ng-deep .mat-mdc-form-field-subscript-wrapper { display: none; }` to suppress reserved subscript space
  - Files modified: `client/src/app/components/rdio-scanner/admin/config/tags/tags.component.html`, `client/src/app/components/rdio-scanner/admin/config/tags/tags.component.scss`

- **Tools sidebar rendering as horizontal bar instead of vertical sidebar**
  - Root cause: `ViewEncapsulation.None` was missing from the `@Component` decorator; without it Angular's emulated view encapsulation scoped and broke the flex-direction styles
  - Added `encapsulation: ViewEncapsulation.None` to match the pattern used by `config.component.ts`
  - Files modified: `client/src/app/components/rdio-scanner/admin/tools/tools.component.ts`

### Copyright

- Added Thinline Dynamic Solutions copyright headers to all files created or significantly modified during this release cycle (33 files)
- Chrystian Huot's original copyright is retained at the top of all files derived from the upstream rdio-scanner codebase
- Files modified: all `.ts`, `.html`, and `.scss` files listed in the sections above

## Version 7.0 Beta 9.5 - Released TBD

### Bug Fixes

- **Audio conversion improvements**
  - Re-implemented Opus codec support alongside AAC/M4A
  - Admin page now allows codec selection (AAC recommended, Opus for lower bandwidth)
  - Updated FFmpeg filters for clearer audio quality with reduced background noise
  - Conservative normalization mode: Gentle highpass/lowpass (80Hz-8kHz), moderate loudnorm (I=-16, TP=-2.0)
  - Standard normalization mode: Balanced filtering (100Hz-7kHz), higher loudness (I=-12, TP=-1.5)
  - Aggressive normalization mode: Tighter bandwidth (120Hz-6kHz), FFT denoise, loudest output (I=-10, TP=-1.5)
  - Maximum normalization mode: Narrowest bandwidth (150Hz-5kHz), stronger denoise, maximum loudness (I=-8, TP=-1.0)
  - Bitrate range extended from 16-512 kbps (admin configurable)
  - Opus encoding: 48kHz stereo, optimized for voice (VOIP mode)
  - AAC encoding: 44.1kHz stereo, optimized for universal compatibility
  - Fixed Opus sample rate error (Opus only supports 8/12/16/24/48 kHz, not 44.1 kHz)
  - Removed hardcoded bitrate limits - now fully controlled by admin settings
  - Files modified: `server/ffmpeg.go`, `server/options.go`, `server/defaults.go`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`, `client/src/app/components/rdio-scanner/admin/admin.service.ts`

## Version 7.0 Beta 9.4 - Released TBD

### Enhancements

- **Per-system no-audio monitoring with independent timers**
  - Complete refactor of no-audio monitoring from fixed 5-minute global checks to per-system dynamic timers
  - Each system now monitors at its own threshold interval (1 min threshold = checks every 1 min, 2 hours = checks every 2 hours)
  - Monitoring automatically detects setting changes and restarts with new interval
  - Stops monitoring when alerts are disabled globally or per-system
  - Added functions: `MonitorNoAudioForSystem()`, `StartNoAudioMonitoringForAllSystems()`, `StartNoAudioMonitoringForSystem()`, `RestartNoAudioMonitoringForSystem()`
  - Files modified: server/system_alert.go, server/admin.go

- **Comprehensive logging for no-audio monitoring**
  - Added detailed logging at every step of no-audio monitoring
  - Logs show: system checks, threshold comparisons, alert creation, skip reasons
  - Makes troubleshooting no-audio alerts much easier
  - Files modified: server/system_alert.go

- **Simplified to AAC/M4A audio encoding only**
  - Removed Opus codec option - all new calls now encode as AAC/M4A for universal compatibility
  - Legacy Opus files can still be played, but new encoding is AAC only
  - Fixes audio quality issues on iPhone 16/17 Pro Max (Opus resampling caused muffled audio)
  - Admin UI simplified - only bitrate selection (32-128 kbps), codec is always AAC
  - Default bitrate: 48 kbps (good quality, reasonable file size)
  - Recommended: 48 kbps (better) or 64 kbps (excellent)
  - Files modified: `server/options.go`, `server/ffmpeg.go`, `server/thinline-radio.ini`, `client/src/app/components/rdio-scanner/admin/config/options/options.component.html`

### Bug Fixes

- **System health alerts toggle reverting bug**
  - Fixed issue where the system health alerts master toggle would revert to the opposite state after clicking
  - The toggle was double-inverting the value (once by ngModel, once by the handler)
  - Files modified: client/src/app/components/rdio-scanner/admin/system-health/system-health.component.ts

- **Slow response when changing system health alert settings**
  - Removed unnecessary `Options.Read()` calls that were reloading all options from database after every save
  - Settings now respond instantly instead of taking several seconds
  - Files modified: server/admin.go (SystemHealthAlertsEnabledHandler, SystemHealthAlertSettingsHandler)

- **No audio alerts not sending push notifications**
  - Changed `MonitorNoAudio()` to use `CreateSystemAlert()` method (same as transcription failures)
  - Now properly sends push notifications to all system admins via `SendSystemAlertNotification()`
  - Fixed TODO comment that said push notifications weren't implemented
  - Files modified: server/system_alert.go

- **No audio alerts not triggering for systems with no calls**
  - Fixed issue where systems with no calls in database were being skipped
  - Now creates alerts for systems with no calls (shows "has no calls in database" message)
  - Files modified: server/system_alert.go

- **No audio alerts now only keep latest per system**
  - Automatically dismisses previous no-audio alerts for a system when creating a new one
  - Prevents accumulation of duplicate "No Audio Received" alerts for the same system
  - Users only see the most recent status update per system
  - Files modified: server/system_alert.go

- **Auto-restart monitoring when settings change**
  - Monitoring automatically restarts when system health alert settings are updated via admin interface
  - Ensures new thresholds take effect immediately without manual server restart
  - Files modified: server/admin.go (SystemHealthAlertsEnabledHandler, SystemHealthAlertSettingsHandler, SystemNoAudioSettingsHandler)

- **Extended SystemAlertData struct**
  - Added fields: `SystemLabel`, `Threshold`, `LastCallTime`, `MinutesSinceLast`
  - Better support for no-audio alert data
  - Files modified: server/system_alert.go

- **REMOVED: Disabled tone removal/trimming in both Go server and Whisper server - focusing on Whisper configuration instead**
  - Root cause analysis: Both the Go server (FFT tone detection) and Whisper server (Silero VAD) were trying to remove/skip tones before transcription
  - The tone removal logic added significant complexity and wasn't reliably working
  - Detection was either too sensitive (removing voice) or too lenient (missing tones)
  - **New approach:** Let Whisper handle full audio and configure it to ignore tones
  - **Changes to Go server (`server/transcription_queue.go`):**
    - Removed all tone detection and removal logic from transcription pipeline
    - Transcription now always uses original audio (no filtering)
    - Simplified codebase significantly
  - **Changes to Whisper server (`whisper/whisper_server.py`):**
    - Removed Silero VAD tone-skipping logic that was trimming audio before speech detection
    - Now transcribes full audio from start to finish
    - **Improved Whisper parameters to handle tones:**
      - `no_speech_threshold`: Raised from **0.3 → 0.6** to better skip tone-only segments
      - `logprob_threshold`: Lowered from **-0.8 → -1.0** to be more strict (skip low-confidence segments)
      - `initial_prompt`: Added default prompt: *"This is radio dispatch audio. Ignore alert tones and beeps. Transcribe only spoken words."*
      - This guides Whisper to focus on speech and ignore tones
    - Removed Silero VAD dependencies and functions (no longer needed)
  - **Result:** Simpler codebase, Whisper handles tones naturally through better configuration
  - Files modified: `server/transcription_queue.go`, `whisper/whisper_server.py`

- **CRITICAL: Fixed tone-only calls being transcribed with original audio causing hallucinations and incorrect pending tone attachments**
  - Root cause: When tone removal failed or produced very small filtered audio (<1000 bytes), the system fell back to transcribing the **original audio with tones still present**
  - This caused Whisper to hallucinate on tone-only calls (e.g., "THE FOLLOWING IS A WORK OF FICTION...")
  - The hallucinated transcript was then treated as a "voice call," causing the system to incorrectly attach pending tones to it
  - **Problem scenarios:**
    1. Tone filtering failed (ffmpeg error) → used original audio → hallucination
    2. Filtered audio too small (< 1000 bytes, mostly/all tones) → used original audio → hallucination
  - **Fixed:**
    - When tone filtering **fails**, skip transcription entirely (mark as completed with empty transcript)
    - When filtered audio is **too small** (< 1000 bytes), skip transcription entirely (don't fall back to original)
    - These calls are now correctly marked as "tone-only" with empty transcripts
    - Prevents hallucinated transcripts from being attached to pending tones
    - Prevents wasted Whisper API calls on unusable audio
  - Log messages now clearly indicate: "skipping transcription (tone-only call)" or "skipping transcription (tone filtering failed)"
  - Debug logs show: "SKIPPING TRANSCRIPTION - Filtered audio too small" or "FILTERING FAILED ... Skipping transcription to prevent hallucinations"
  - Files modified: `server/transcription_queue.go`

- **Fixed Opus audio sounding overly amplified, distorted, and muffled compared to raw audio**
  - Root cause: Opus bitrate was set too low (16 kbps) for normalized audio, causing audible distortion
  - When audio normalization is applied (loudnorm + limiter), the 16 kbps bitrate couldn't handle the processed signal
  - Result: Opus audio sounded "over-amplified," "distorted," and "muffled" compared to the original
  - Fixed: Increased Opus bitrate from 16 kbps to 24 kbps
  - 24 kbps provides better quality for normalized/processed voice audio while still maintaining small file sizes
  - Opus at 24 kbps is still significantly smaller than AAC at 32 kbps (previous default)
  - Files modified: `server/ffmpeg.go`

### Enhancements

- **Implemented Systems visibility toggle dialog (GitHub issue - stale button)**
  - Root cause: "Systems" button in Channel Select was present but non-functional (stale button)
  - The button existed but `showSystemsModal()` was just a TODO placeholder
  - Infrastructure was already in place (`hiddenSystems` Set and `getVisibleSystems()` filtering) but no UI to manage it
  - Fixed: Created new `SystemsVisibilityDialogComponent` dialog that allows users to show/hide systems
  - Dialog displays all systems with checkboxes to toggle visibility
  - Hidden systems are persisted to localStorage and restored on page load
  - Hidden systems are filtered out from the Channel Select list (only visible systems shown)
  - Matches functionality available in mobile app
  - Users can now customize which systems appear in their Channel Select view
  - Files modified: client/src/app/components/rdio-scanner/select/select.component.ts, client/src/app/components/rdio-scanner/rdio-scanner.module.ts
  - Files created: client/src/app/components/rdio-scanner/select/systems-visibility-dialog.component.ts, systems-visibility-dialog.component.html, systems-visibility-dialog.component.scss

### Bug Fixes

- **Fixed hidden systems still being included in livefeed and affected by Enable All/Disable All**
  - Root cause: When systems were hidden via the Systems visibility dialog, they were still included in the livefeed map sent to the server
  - Hidden systems were also being toggled when clicking "Enable All" or "Disable All" buttons
  - This caused users to hear audio from hidden systems even though they were hidden in the UI
  - Fixed #1: Updated `toggleAllTalkgroups()` to only affect visible systems (iterates through `getVisibleSystems()`)
  - Fixed #2: Updated `isAllEnabled()`, `isPartiallyEnabled()`, `getEnabledCount()`, and `getTotalCount()` to only count visible systems
  - Fixed #3: Updated `startLivefeed()` in service to filter out hidden systems from livefeed map before sending to server
  - Hidden systems are now completely excluded from livefeed - they won't receive audio even if their talkgroups are enabled
  - Enable All/Disable All buttons now only affect visible systems, matching user expectations
  - Files modified: client/src/app/components/rdio-scanner/select/select.component.ts, client/src/app/components/rdio-scanner/rdio-scanner.service.ts

- **Fixed favorites list system Enable/Disable buttons enabling all talkgroups instead of only favorited ones**
  - Root cause: When clicking star on a tag to add favorites, it correctly added only that tag's talkgroups to favorites
  - However, clicking "Enable" button on the system in favorites list would enable ALL talkgroups in that system
  - This happened because `setSystemTalkgroupsStatus()` method always called `avoid({ system, status })` which affects all talkgroups
  - The same method was used in both the favorites view and the all-systems view, causing incorrect behavior in favorites context
  - Additionally, the system stats showed total talkgroup count (e.g., "3 / 110 total") instead of favorited count
  - Fixed #1: Created new `setFavoriteSystemTalkgroupsStatus()` method that only enables/disables favorited talkgroups
  - New method filters `favoriteItems` to get only talkgroups marked as favorites for that system
  - Fixed #2: Created new `getFavoriteTalkgroupsCount()` method to return count of favorited talkgroups in a system
  - System Enable/Disable buttons in favorites view now use the new method to respect favorites selection
  - System stats in favorites view now show "3 / 20 total" where 20 is the favorited count, not total system talkgroups
  - System enable count in favorites list now correctly reflects only the favorited talkgroups that are enabled
  - Files modified: client/src/app/components/rdio-scanner/select/select.component.ts, client/src/app/components/rdio-scanner/select/select.component.html

- **Fixed web browser Channel Select clearing sporadically when auto-populate adds new talkgroups (GitHub issue #104)**
  - Root cause: The `rebuildLivefeedMap()` function used a loose falsy check (`&&`) to determine if talkgroups existed in saved selections
  - When `this.livefeedMap[sys.id][tg.id]` existed but had falsy properties, it was incorrectly treated as non-existent
  - This caused existing talkgroup selections to be reset to `active: false` instead of being preserved
  - Happened sporadically when CFG messages were sent after auto-populate added new talkgroups to hidden or public systems
  - Fixed: Changed existence check from `this.livefeedMap[sys.id] && this.livefeedMap[sys.id][tg.id]` to explicit `!== undefined` checks
  - Now uses: `this.livefeedMap[sys.id] !== undefined && this.livefeedMap[sys.id][tg.id] !== undefined`
  - This ensures existing talkgroup selections are always preserved regardless of their property values
  - New talkgroups from auto-populate are correctly set to `active: false` without affecting existing selections
  - Web browser now behaves consistently with mobile app (which already handled this correctly)
  - Files modified: client/src/app/components/rdio-scanner/rdio-scanner.service.ts

- **CRITICAL: Fixed transcription tone removal silently failing with "parsing N: invalid syntax" error**
  - Root cause: `RemoveTonesFromAudio()` was trying to get audio duration using `ffprobe`, which returns "N/A" for piped/streamed audio
  - Error: `FILTERING FAILED: failed to parse duration: strconv.ParseFloat: parsing "N": invalid syntax`
  - When duration detection fails, the function returns original audio with tones still present, causing Whisper to hallucinate text like "THE FOLLOWING IS A WORK OF FICTION..."
  - **Problem:** Both `ffprobe` and `ffmpeg` return "N/A" for duration when audio is piped through stdin (not written to disk), regardless of format (MP3, M4A, WAV, Opus)
  - **Solution:** Parse WAV header directly to calculate duration from PCM sample data (no external tools needed)
  - **Architecture:** Raw audio → WAV (tone removal) → WAV (transcription) | Raw audio → Opus (streaming/storage only)
  - **Critical:** Opus should NEVER be transcribed - it's only for streaming and storage; WAV is used for all transcription and tone removal
  - Fixed #1: `RemoveTonesFromAudio()` now converts input audio to WAV before processing (consistent with tone detection)
  - Fixed #2: Duration is calculated directly from WAV header: `duration = (sample_count / channels) / sample_rate`
  - Fixed #3: Eliminates dependency on `ffprobe` for duration detection (which fails with piped audio)
  - Fixed #4: Tone removal outputs WAV (not Opus) for Whisper transcription
  - Fixed #5: Simplified and robust - single conversion step, direct header parsing, no external tool failures
  - Fixed #6: Consistent processing - both tone detection and removal now use the same WAV-based approach
  - Enhancement: Added comprehensive transcription tone removal debug logging system
  - New debug logger: `TranscriptionDebugLogger` writes to `transcription-tone-debug.log` (separate from tone detection logs)
  - Debug system logs: detected tones (frequency, duration, timing), filtering success/failure, ffmpeg errors, and audio processing details
  - Controlled by existing `EnableDebugLog` config setting (same as tone detection debug logs)
  - Admins can now review detailed logs to diagnose tone removal issues and verify the process is working correctly
  - **All ffmpeg errors are now visible in logs** (previously silent failures with "N" parsing errors)
  - Files modified: server/tone_detector.go, server/debug_logger.go, server/controller.go, server/transcription_queue.go

## Version 7.0 Beta 9.3 - Released TBD

### Bug Fixes

- **CRITICAL: Fixed bug where user alert preferences and FCM tokens were being cleared on config save**
  - Root cause #1: Database CASCADE DELETE constraints on `userAlertPreferences.userId` and `deviceTokens.userId` automatically deleted data when users were updated
  - Root cause #2: Migration in beta 9.2 only dropped constraints but didn't recreate them without CASCADE DELETE
  - When saving config, user records are updated, triggering CASCADE DELETE of all related alert preferences and FCM tokens
  - Database fix: Migration now properly recreates foreign key constraints WITHOUT CASCADE DELETE (defaults to NO ACTION)
  - Updated migration function `migrateRemoveUserAlertPreferencesCascadeDelete` to drop AND recreate constraints
  - Database constraints now prevent automatic deletion when parent records are updated
  - User alert preferences and FCM tokens now persist across all config save operations
  - Files modified: server/migrations.go

- **Fixed keyword list IDs becoming orphaned when deleting keyword lists or importing from Radio Reference**
  - Root cause #1: When deleting keyword lists via API, references in `userAlertPreferences.keywordListIds` JSON arrays weren't being cleaned up
  - Root cause #2: Radio Reference imports were deleting ALL keyword lists and recreating them with new auto-incremented IDs
  - Keyword lists are user-defined and have nothing to do with Radio Reference data, yet they were being wiped on every RR import
  - Migration `migrateFixKeywordListIds` would fix orphaned IDs on startup, but problems would recur after deletions or RR imports
  - Fixed #1: DELETE endpoint now cleans up references in all user alert preferences before deleting keyword list
  - Fixed #2: Radio Reference imports now skip keyword list processing entirely, preserving user's keyword lists and their IDs
  - Only full backup/restore operations (which include `keywordListId` field) will replace keyword lists with preserved IDs
  - Orphaned keyword list IDs no longer occur from deletions or Radio Reference imports
  - Files modified: server/api.go, server/admin.go

## Version 7.0 Beta 9.2 - Released TBD

### Enhancements

- **Enhanced API error logging with additional context (GitHub issue #88)**
  - Root cause: API errors like "Invalid credentials" and "Incomplete call data: no talkgroup" provided no details about source IP, endpoint, or user agent
  - Made troubleshooting difficult as admins couldn't identify where unauthorized access attempts or invalid API calls were coming from
  - Fixed: Added new `exitWithErrorContext()` function that logs comprehensive request details (source IP, HTTP method, endpoint path, user agent)
  - Handles proxy headers (X-Forwarded-For, X-Real-IP) to capture real client IP behind proxies/load balancers
  - Updated critical API error paths: invalid credentials (login endpoints), incomplete call data (call upload)
  - Also enhanced admin login logging for failed attempts, rate limiting, and localhost-only violations
  - Logs now show format: "api: [error message] | IP=[client_ip] | Endpoint=[method path] | UserAgent=[agent]"
  - Example: "api: Invalid credentials | IP=192.168.1.100 | Endpoint=POST /api/user/login | UserAgent=Mozilla/5.0..."
  - Admin logs: "admin: Invalid login attempt | IP=127.0.0.1 | Endpoint=POST /api/admin/login | UserAgent=Chrome/120.0..."
  - Admins can now identify problematic API clients, unauthorized access attempts, and misconfigured upload systems
  - Files modified: server/api.go, server/admin.go

### Bug Fixes

- **CRITICAL: Fixed bug where importing sites/talkgroups from Radio Reference would wipe out all user alert preferences (INCOMPLETE FIX - see beta 9.3)**
  - Root cause: Database CASCADE DELETE constraints on `userAlertPreferences` table automatically deleted preferences when talkgroups were updated/deleted
  - When talkgroups are written to database, old ones are deleted and recreated, triggering CASCADE DELETE of all related user preferences
  - Database fix: Attempted to remove CASCADE DELETE foreign key constraints from `userAlertPreferences.systemId` and `userAlertPreferences.talkgroupId`
  - Client-side fix: Excluded `userAlertPreferences` and `deviceTokens` from regular config saves (only included in full imports)
  - Server-side fix: User alert preferences and device tokens are now only deleted/reimported during explicit full configuration imports
  - **NOTE: Migration was incomplete - only dropped constraints but didn't recreate them. Fixed properly in beta 9.3**
  - Files modified: server/postgresql.go, server/migrations.go, server/database.go, server/admin.go, client/src/app/components/rdio-scanner/admin/config/config.component.ts

- **Fixed system alerts not clearing on first click (GitHub issue #96)**
  - Root cause: Frontend was using POST method but backend expected PUT for RESTful compliance
  - Alert dismissal required multiple clicks to work, especially on busy servers
  - Fixed: Updated backend to accept both POST and PUT methods for dismissing alerts
  - Updated frontend to use PUT method as originally intended
  - Files modified: server/admin.go, client/src/app/components/rdio-scanner/admin/admin.service.ts

- **Fixed per-system no-audio alert settings not saving reliably**
  - Root cause: Frontend was saving entire config JSON which caused race conditions on high-traffic servers (100+ calls/min)
  - Saving per-system settings would fail intermittently due to concurrent config modifications
  - Fixed: Added dedicated API endpoint `/api/admin/system-no-audio-settings` for atomic updates
  - Now updates only the specific system's settings without loading/saving entire config
  - Files modified: server/admin.go, server/main.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.ts

- **Fixed double lossy audio conversion degrading transcription quality (GitHub issue #91)**
  - Root cause: Audio was being converted twice through lossy codecs before transcription
  - Original flow: SDRTrunk MP3 (16kbps) → Opus/AAC conversion → WAV conversion for transcription
  - Each lossy conversion degrades audio quality, making transcription less accurate
  - Tone detection was already using original audio (before Opus conversion), but transcription was not
  - Fixed: Transcription now uses the original raw audio (MP3 from SDRTrunk) before Opus/AAC conversion
  - This avoids double lossy conversion and provides same quality audio to transcription as tone detection gets
  - New flow: SDRTrunk MP3 (16kbps) → WAV conversion for transcription (single conversion)
  - Added `OriginalAudio` and `OriginalAudioMime` fields to Call struct and TranscriptionJob struct
  - Controller stores original audio before encoding and passes it to transcription queue
  - Transcription worker now uses original audio, falling back to converted audio if original unavailable
  - Files modified: server/call.go, server/controller.go, server/transcription_queue.go

- **Fixed talkgroup CSV import inserting talkgroups in reverse order**
  - Root cause: CSV import component was using `unshift()` method which adds items to the beginning of the array
  - When importing a CSV file, each talkgroup was prepended to the list, resulting in reverse order
  - This made the talkgroups appear in opposite order from the CSV file when not sorting by ID or name
  - Fixed: Changed `unshift()` to `push()` to append talkgroups in correct order
  - Talkgroups now import in the same order as they appear in the CSV file
  - Files modified: client/src/app/components/rdio-scanner/admin/tools/import-talkgroups/import-talkgroups.component.ts

- **Fixed audio playback duplication when toggling channels during livefeed (GitHub issue #93)**
  - Root cause: When user toggled systems/talkgroups in Channel Select while livefeed was running with backlog enabled, the client sent a new LivefeedMap to server
  - Server's `ProcessMessageCommandLivefeedMap()` always called `sendAvailableCallsToClient()` on every LivefeedMap update
  - This re-sent all backlog audio (e.g., 1 minute of prior calls) every time a channel was toggled
  - With hundreds of calls in the backlog, the queue would fill with duplicate transmissions
  - Fixed: Added `BacklogSent` flag to Client struct to track whether initial backlog has been sent for current livefeed session
  - Server now only sends backlog on initial livefeed start (when transitioning from all-off to any-on state)
  - Channel toggles during active livefeed no longer re-send backlog audio
  - Flag resets when livefeed is fully stopped (all channels off), allowing backlog to be sent again on next livefeed start
  - Users can now toggle channels without experiencing audio queue duplication
  - Files modified: server/client.go, server/controller.go

- **Fixed tag validation error when assigning manually created tags to talkgroups (GitHub issue #95)**
  - Root cause: After saving config, Angular's change detection wasn't properly updating child components with fresh data containing database-assigned IDs
  - When creating a new tag and saving, the server assigned an ID and returned the updated config, but form rebuilding with OnPush change detection didn't propagate to child components
  - Tag dropdown would show newly created tags but without IDs, causing "Tag required" error when selected
  - This only worked after manual browser refresh which fully reinitialized all components
  - Fixed: Page now automatically reloads after save to ensure all components get fresh data with database-assigned IDs (same as manual refresh)
  - Users can now create tags and immediately assign them after save completes
  - Files modified: client/src/app/components/rdio-scanner/admin/config/config.component.ts, client/src/app/components/rdio-scanner/admin/config/config.component.html, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html

- **Fixed FFmpeg version detection for FFmpeg 8.0+ (GitHub issue #92)**
  - Root cause: Version detection regex only matched single-digit version numbers (e.g., 4.3)
  - FFmpeg 8.0.1+ versions failed regex pattern `([0-9])` which only captures 0-9, not multi-digit numbers
  - This caused server to incorrectly fall back to `dynaudnorm` filter instead of using `loudnorm` filter
  - Users saw warning "FFmpeg 4.3+ required for loudnorm filter" despite having FFmpeg 8.0.1 installed
  - Fixed: Updated regex pattern from `([0-9])\.([0-9])` to `([0-9]+)\.([0-9]+)` to match multi-digit versions
  - Server now correctly detects FFmpeg 8.0.1, 10.2.1, and other multi-digit versions
  - Audio normalization now uses proper `loudnorm` filter (EBU R128 standard) instead of fallback `dynaudnorm`
  - Files modified: server/ffmpeg.go

- **Fixed talkgroup blacklist not working properly**
  - Root cause: Admin panel was using wrong field (`id` - database primary key) instead of `talkgroupRef` (radio reference ID) when adding to blacklist
  - Server blacklist checking uses `talkgroupRef` to match incoming calls, but admin was storing database IDs in blacklist string
  - This caused blacklisted talkgroups to persist and continue receiving calls after being blacklisted
  - Fixed: Changed `blacklistTalkgroup()` method to use `talkgroup.value.talkgroupRef` instead of `talkgroup.value.id`
  - Blacklisted talkgroups are now properly rejected when calls arrive
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts, rdio-scanner-master/client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts

- **Fixed talkgroup pagination breaking bulk actions (GitHub issue #97)**
  - Root cause: Bulk action methods were using paginated indices (0-49 for each page) directly on the full talkgroups array
  - When selecting talkgroups on page 2+, bulk actions (Assign Tag/Group) were applied to wrong talkgroups at those positions on page 1
  - Example: Selecting item 5 on page 2 (actual index 55) would apply action to item 5 on page 1 (actual index 5)
  - Fixed: Added `getFullTalkgroupIndex()` helper method to map paginated index to full array index
  - Updated `toggleTalkgroupSelection()` and `isTalkgroupSelected()` to use full array indices for selection tracking
  - Bulk actions now correctly apply to the talkgroups selected on any page
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts

## Version 7.0 Beta 9.1 - Released TBD

### Breaking Changes

- **Push notifications migrated from OneSignal to Firebase Cloud Messaging (FCM)**
  - Scanner server now uses FCM tokens for push notifications instead of OneSignal player IDs
  - Device registration endpoint updated to accept `fcm_token` and `push_type` fields
  - Legacy OneSignal tokens (`token` field) automatically fallback for backward compatibility
  - **Test push notifications**: Now use per-device sound preferences from database
  - **Platform-specific sound handling**: iOS devices receive sound names without extensions; Android devices receive sound with `.wav` extensions
  - **Bug fix**: Scanner server no longer overwrites platform-specific sounds - each platform (iOS/Android) now uses its own device's sound preference
  - Files modified: server/push_notification.go

## Version 7.0 Beta 9 - Released TBD

### Bug Fixes

- **Relay Server: Temporarily bypassed push notification subscription validation**
  - Temporary fix to allow all push notifications through without any validation
  - Bypasses both database checks and subscription validation due to app sync account sign-out issues
  - All player IDs are now passed directly to OneSignal without validation
  - OneSignal will handle filtering of invalid player IDs on their end
  - Users can't get a player ID until they subscribe in the mobile app anyway, so validation is redundant
  - Original validation logic (database checks and subscription verification) preserved in comments for easy restoration
  - TODO: Re-enable validation once app sync account issues are resolved
  - Files modified: relay-server/internal/api/api.go

- **Fixed talkgroup sorting not persisting properly**
  - Root cause: Admin panel FormArray was not being reordered to match display order
  - When saving config after modifying other sections, talkgroups were saved in database ID order instead of custom sort order
  - Client-side fix: FormArray is now reordered to match display order (sorted by Order field) on load
  - Server-side fix: Changed all talkgroup sorts to stable sorts with secondary sort key (talkgroup ID) to prevent random shuffling
  - AutoPopulate fix: New talkgroups now get Order = max(existing orders) + 1 instead of 0, preventing them from jumping to the top
  - Fixed typo in talkgroup.ToMap() where Order field was incorrectly mapped as "talkgroup" instead of "order"
  - Talkgroup custom sort order now persists correctly across saves, page refreshes, and server restarts
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts, server/controller.go, server/talkgroup.go, server/system.go

- **Fixed new talkgroups/systems auto-enabling for all users (GitHub issue #85)**
  - Root cause: Web client's `rebuildLivefeedMap()` was defaulting new talkgroups to enabled if their group/tag wasn't explicitly Off
  - This caused newly created or auto-populated talkgroups to automatically appear in all users' live feeds
  - **Web client fix**: New talkgroups now default to `active: false` in livefeed map, requiring users to manually enable them in Channel Select
  - **Mobile app**: Already correctly defaulted new talkgroups to disabled state (`false`) in `_mergeTalkgroupStates()`
  - Users must now explicitly enable new talkgroups/systems before they appear in live feed
  - Prevents unexpected audio from new sources users haven't selected
  - Files modified: client/src/app/components/rdio-scanner/rdio-scanner.service.ts

- **Fixed system no-audio alerts foreign key constraint error**
  - Root cause: System-generated no-audio alerts were passing 0 for `createdBy` field instead of NULL
  - This violated the foreign key constraint requiring `createdBy` to reference a valid user or be NULL
  - Fix: Changed `createdBy` value from 0 to NULL for system-generated alerts
  - Error message: `ERROR: insert or update on table "systemAlerts" violates foreign key constraint "systemAlerts_createdBy_fkey" (SQLSTATE 23503)`
  - Files modified: server/system_alert.goR

### New Features

- **Per-system no-audio alert configuration with simplified monitoring**
  - Replaced complex adaptive monitoring with simple per-system threshold configuration
  - Each system now has individual "No Audio Alerts" toggle and threshold (minutes) setting
  - Configured in Admin → System Health → Per-System No Audio Settings
  - Removed: Adaptive threshold calculation, historical data analysis, multipliers, time-of-day learning
  - New simple logic: Alert if system hasn't received audio in X minutes (configurable per-system)
  - Defaults: Enabled with 30-minute threshold for all systems
  - Global "No Audio Alerts Enabled" toggle still acts as master switch
  - Monitoring runs every 5 minutes and checks each enabled system
  - Files modified: server/system.go, server/postgresql.go, server/migrations.go, server/system_alert.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.ts, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.html

- **Per-talkgroup exclusion from preferred site detection**
  - New "Exclude from Preferred Site Detection" option for individual talkgroups
  - Useful for interop/patched talkgroups that receive calls from multiple physical P25 systems
  - When enabled, talkgroup bypasses advanced duplicate detection and uses legacy time-based detection
  - Prevents unnecessary delays for talkgroups that can originate from sites outside preferred site configuration
  - Configured in Admin → Config → Systems → Talkgroups
  - Files modified: server/talkgroup.go, server/postgresql.go, server/migrations.go, server/controller.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html

- **Automatic site identification by frequency**
  - System automatically determines which site a call originated from by matching call frequency against configured site frequencies
  - New `GetSiteByFrequency()` method searches within a system's sites for frequency matches
  - Uses 10 kHz tolerance (0.01 MHz) for frequency matching to account for variations
  - Applies during call ingestion and before database write
  - Only searches within the specific system the call belongs to
  - Populates `siteRef` field automatically when not provided by upload source
  - Files modified: server/site.go, server/call.go, server/controller.go

- **Advanced duplicate call detection system with intelligent site and API key prioritization**
  - Introduces two duplicate detection modes: Legacy (time-based only) and Advanced (site + frequency + API key aware)
  - **Legacy Mode**: Original behavior - rejects duplicate calls within configurable time window
  - **Advanced Mode**: Enhanced detection using preferred sites, frequency validation, and API key enforcement
  - **Preferred Sites**: Mark sites as preferred; calls from preferred sites are accepted immediately and cancel queued secondary site calls
  - **Secondary Site Queueing**: Calls from non-preferred sites are held for configurable time (default 2 seconds); automatically processed if no preferred site call arrives
  - **Preferred API Keys**: Assign preferred upload API keys to systems or talkgroups; preferred API key calls are prioritized over others
  - **Frequency Validation**: Sites can have configured frequencies for validation in advanced mode
  - **Smart Fallback**: Automatically falls back to legacy time-based detection if advanced configuration (sites, API keys) is not configured
  - **Separate Time Windows**: Independent configurable time frames for legacy and advanced modes
  - **Call Queue System**: New intelligent queueing system for delayed call ingestion with automatic cancellation
  - Configuration: Admin → Config → Options → Duplicate Call Detection
  - Files added: server/call_queue.go
  - Files modified: server/controller.go, server/call.go, server/api.go, server/options.go, server/defaults.go, server/migrations.go, server/site.go, server/system.go, server/talkgroup.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/config/options/options.component.html, client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.html, client/src/app/components/rdio-scanner/admin/config/systems/talkgroup/talkgroup.component.html

- **Site configuration enhancements with P25 system support**
  - **Site ID as string**: Changed from numeric to string format to preserve leading zeros (e.g., "001", "021", "050")
  - **RFSS field**: Added Radio Frequency Sub-System ID field for P25 Phase 2 systems
  - **Frequencies array**: Sites can now store multiple frequencies for frequency validation in advanced duplicate detection
  - **Preferred site flag**: Mark one site per system as preferred for advanced duplicate detection
  - Backward compatibility: Existing numeric site IDs automatically converted to strings during migration
  - Database migration handles type conversion from INTEGER to TEXT for siteRef column
  - Files modified: server/site.go, server/migrations.go, server/call.go, server/api.go, server/dirwatch.go, server/parsers.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/config/systems/site/site.component.html

- **Radio Reference import improvements with comprehensive state persistence**
  - **Full state persistence**: All selections, loaded data, and filters automatically saved and restored across page reloads
  - **Persistent data**: Import type, target system, country, state, county, selected system, categories, talkgroups, and sites
  - **Site import enhancements**: Added site selection with checkboxes, pagination (25/50/100/250 per page), and bulk selection options
  - **Frequency import**: Sites imported from Radio Reference now include all frequencies from the siteFreqs data
  - **RFSS import**: RFSS (Radio Frequency Sub-System) values are now imported and assigned to sites
  - **Improved site review**: Separate review table for sites showing RFSS, Site ID, Name, County, Latitude, Longitude, and Frequencies
  - **Site filtering**: Search sites by ID, name, or county with real-time filtering
  - **Clear saved state**: Added button to manually clear saved state if needed
  - **Better UX**: No need to re-query dropdowns or reselect options when returning to the import page
  - Files modified: client/src/app/components/rdio-scanner/admin/tools/radio-reference-import/radio-reference-import.component.ts, client/src/app/components/rdio-scanner/admin/tools/radio-reference-import/radio-reference-import.component.html, server/radioreference.go

### New Features

- **Simplified user registration settings for better UX**
  - Removed confusing "Public Registration Mode" sub-option dropdown (Codes Only / Email Invites Only / Both)
  - Public registration now defaults to supporting both codes and email invites by default
  - Cleaner, more intuitive admin interface with fewer configuration steps
  - Files modified: client/src/app/components/rdio-scanner/admin/config/user-registration/user-registration.component.html, client/src/app/components/rdio-scanner/admin/config/user-registration/user-registration.component.ts

### Bug Fixes

- **Fixed tone detection for overlapping two-tone paging sequences**
  - Relaxed sequencing requirements to support overlapping tones (common in two-tone paging)
  - Changed from requiring "B-tone must end after A-tone ends" to "B-tone must start after A-tone starts"
  - Now properly detects both sequential tones (A then B) and overlapping tones (A+B simultaneously)
  - Allows B-tone to start anytime during A-tone's duration (full overlap support)
  - Files modified: server/tone_detector.go

- **Improved tone detection for closely-spaced frequencies**
  - Added local maximum (peak) detection to FFT analysis
  - Only processes local maxima instead of all bins above threshold
  - Better separates closely-spaced tones (e.g., 556 Hz and 598 Hz with 42 Hz separation)
  - Prevents false merging of distinct simultaneous tones
  - Files modified: server/tone_detector.go

- **Fixed tone tolerance calculation in debug output**
  - Corrected tolerance calculation from `frequency * tolerance` to `tolerance * 500 Hz`
  - Debug output now shows accurate tolerance values matching actual detection logic
  - Example: 0.04 tolerance now correctly displays as ±20 Hz instead of ±22.24 Hz (for 556 Hz tone)
  - Files modified: server/tone_detector.go

- **Fixed SQL error when inserting calls with empty siteRef**
  - Converts string `siteRef` to integer before database insertion
  - Defaults to 0 when siteRef is empty or invalid
  - Resolves "syntax error at or near )" error in PostgreSQL
  - Files modified: server/call.go

- **Fixed admin purge functionality display issues**
  - "Purge All Logs" button now correctly shows it only deletes logs (not logs and calls)
  - "Purge All Calls" button now correctly shows it only deletes calls (not calls and logs)  
  - Clarified warning text to state each button only affects its specific data type
  - Reduced confirmation steps from 3 to 1 (single typed confirmation with full warning text)
  - Split purging state into separate `purgingCalls` and `purgingLogs` flags
  - Prevents both buttons showing "Purging..." when only one operation is active
  - Files modified: client/src/app/components/rdio-scanner/admin/tools/purge-data/purge-data.component.ts, client/src/app/components/rdio-scanner/admin/tools/purge-data/purge-data.component.html

- **Fixed web app display after transmission ends**
  - Talkgroup description and call info now properly clear when transmission finishes
  - "SCANNING" animation displays correctly when live feed is active and no call is playing
  - Finished call immediately moves to "Last 10 Transmissions" history
  - All call display variables reset to defaults (system, tag, talkgroup, unit, etc.)
  - Prevents stale call information from remaining on screen
  - Files modified: client/src/app/components/rdio-scanner/main/main.component.ts

- **Enhanced user registration and login experience with improved password security**
  - Email addresses are now automatically converted to lowercase in all forms (registration, login, forgot password) to prevent case-sensitivity issues
  - Lowercase conversion happens both as users type and when forms are submitted
  - Added prominent email verification notice after successful registration with visual emphasis
  - Users are now clearly directed to check their email inbox (and spam folder) for the verification link
  - Email verification notice appears in both standalone registration page and main auth screen
  - **Added special character requirement to passwords for improved security**
  - Password requirements now include: 8+ characters, uppercase, lowercase, number, and special character
  - Fixed password validation error overflow by displaying all missing requirements in a single compact line
  - Error format: "Missing: 8+ chars, uppercase, lowercase, number, special char" (only shows what's missing)
  - Prevents text overflow into confirm password field with comma-separated inline format
  - "Passwords do not match" error now correctly appears only on the confirm password field
  - Applied to all authentication forms: user registration, user login, group admin login, and password reset
  - Files modified: client/src/app/components/rdio-scanner/user-registration/user-registration.component.ts, client/src/app/components/rdio-scanner/user-registration/user-registration.component.html, client/src/app/components/rdio-scanner/user-login/user-login.component.ts, client/src/app/components/rdio-scanner/user-login/user-login.component.html, client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.ts, client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.html, client/src/app/components/rdio-scanner/group-admin/group-admin-login.component.ts

- **Restored configurable Whisper transcription worker pool size with safety warnings**
  - Re-added worker pool size configuration for Whisper API transcription (previously removed in Beta 8)
  - Users with sufficient VRAM (8GB+) can now run multiple concurrent Whisper workers for faster transcription processing
  - Default remains at 1 worker for safety and stability
  - **Prominent warnings added in admin UI** about potential transcription failures when using multiple workers with insufficient resources
  - Recommended approach: Start with 1 worker, monitor for failures, and increase only if system has adequate VRAM
  - Cloud providers (Azure, Google, AssemblyAI) can typically handle 3-5+ workers without issues
  - Worker pool size configurable from 1-10 workers with provider-specific hints in UI
  - Configuration: Admin → Config → Options → Transcription Settings → Worker Pool Size
  - Files modified: client/src/app/components/rdio-scanner/admin/config/options/options.component.html, client/src/app/components/rdio-scanner/admin/admin.service.ts, server/transcription_queue.go

- **Configurable loudness normalization presets with multiple loudness targets**
  - Replaced basic/loud normalization with four industry-standard loudness presets
  - **Conservative (-16 LUFS)**: Broadcast TV/radio standard (EBU R128), preserves high dynamic range, safest for all content
  - **Standard (-12 LUFS)**: Modern streaming standard (YouTube, Spotify), 4 dB louder than conservative, recommended default
  - **Aggressive (-10 LUFS)**: Dispatcher/public safety optimized, 6 dB louder with compressed dynamics for consistent volume
  - **Maximum (-8 LUFS)**: Maximum loudness, 8 dB louder than conservative, heavily compressed with minimal dynamics
  - **Bidirectional normalization**: Automatically boosts quiet channels AND reduces loud channels to target level for consistent listening experience
  - **EBU R128 compliant**: Uses FFmpeg's `loudnorm` filter based on broadcast industry standards (LUFS = Loudness Units relative to Full Scale)
  - **Dynamic range control**: Each preset balances loudness target with appropriate dynamic range preservation (LRA values from 11 to 5)
  - **True peak limiting**: Prevents clipping and distortion with appropriate headroom for each loudness level
  - **Enhanced over-modulated signal handling**: Added pre-limiter (`alimiter`) before loudnorm to catch extreme peaks, significantly improves handling of hot/distorted audio
  - **Linear mode processing**: Uses linear mode (`linear=true`) for better quality and more accurate normalization
  - **Dual mono optimization**: Optimized for mono scanner audio sources (`dual_mono=true`)
  - **Fallback for older FFmpeg**: Automatically falls back to `dynaudnorm` filter if FFmpeg < 4.3 (with user warning to upgrade)
  - Solves common issue where some channels are naturally quieter and hard to hear even with normalization
  - Fixes reported issue where over-modulated signals weren't being properly reduced to target levels
  - Provides flexibility for different use cases: monitoring (conservative), general listening (standard), dispatch operations (aggressive/maximum)
  - Admin UI includes helpful descriptions and hints explaining how normalization affects both quiet and loud channels
  - Configuration: Admin → Config → Options → Audio Conversion (select from dropdown)
  - Files modified: server/options.go, server/ffmpeg.go, client/src/app/components/rdio-scanner/admin/config/options/options.component.html

### Performance Improvements

- **Admin systems and units page performance enhancements**
  - **Pagination**: Systems, talkgroups, units, and sites now display in pages of 50 items each
  - **Search functionality**: Added search bars to filter by label, name, or ID for instant results
  - **Cached sorting**: Optimized sorting algorithms to prevent redundant array operations on every change detection
  - **Reduced DOM nodes**: Only renders visible items per page, dramatically improving load times and responsiveness
  - **Real-time filtering**: Search results update instantly with item counts displayed
  - **Backward navigation**: Pagination controls include first/previous/next/last page buttons
  - Significantly improves admin interface performance for systems with hundreds or thousands of talkgroups/units
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/systems.component.ts, client/src/app/components/rdio-scanner/admin/config/systems/systems.component.html, client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts, client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.html

### Bug Fixes

- **Fixed System Health Alert settings save failure (Issue #82)**
  - Added missing database migration for system health alert option keys
  - Users upgrading from older versions were missing required options table entries, causing 500 errors when saving settings
  - Migration now initializes all 16 system health alert options with default values if they don't exist
  - Fixes: systemHealthAlertsEnabled, transcriptionFailureAlertsEnabled, toneDetectionAlertsEnabled, noAudioAlertsEnabled, and related threshold/window/repeat settings
  - Migration runs automatically on server startup for existing installations
  - Issue reported: https://github.com/Thinline-Dynamic-Solutions/ThinLineRadio/issues/82
  - Files modified: server/migrations.go, server/database.go

- **Fixed Radio Reference site frequency parsing**
  - Corrected XML parsing to extract frequencies from `<siteFreqs><item><freq>` nodes
  - Frequencies are now properly parsed and included in site data from Radio Reference API
  - Added comprehensive logging for debugging frequency extraction
  - Files modified: server/radioreference.go

- **Fixed frequency data type in site imports**
  - Corrected frequency storage format from strings to numbers for proper database handling
  - Frequencies now correctly saved as JSON array of float64 values
  - Resolves issue where frequencies appeared in import preview but disappeared after save
  - Files modified: client/src/app/components/rdio-scanner/admin/tools/radio-reference-import/radio-reference-import.component.ts

### Database Changes

- Added `rfss` column to sites table (INTEGER, default 0)
- Changed `siteRef` column type from INTEGER to TEXT to preserve leading zeros
- Added `frequencies` column to sites table (TEXT, JSON array of floats)
- Added `preferred` column to sites table (BOOLEAN, default false)
- Added `preferredApiKeyId` column to systems table (INTEGER, nullable)
- Added `preferredApiKeyId` column to talkgroups table (INTEGER, nullable)
- Added `advancedDetectionTimeFrame` column to options table (INTEGER, default 1000)
- Migration automatically converts existing numeric siteRef values to strings

### Technical Notes

- Call queue system uses in-memory storage with timer-based expiration and cancellation
- Advanced duplicate detection checks database for existing calls before queueing
- Preferred site/API key calls bypass queue and immediately cancel any pending secondary calls
- Secondary calls are automatically processed after timeout if no preferred call arrives
- Site ID string format supports any text format (recommended: zero-padded decimals like "001")
- Frequency validation in advanced mode requires both site frequencies to be configured

## Version 7.0 Beta 8 - Released TBD

### New Features

- **Universal dispatch tone removal for transcription**
  - Added automatic detection and removal of ALL dispatch tones before transcription (200-5000Hz range)
  - Prevents Whisper hallucinations caused by two-tone sequential, quick call, and long tone paging systems
  - Works on all audio regardless of whether tone detection is enabled for the talkgroup
  - Detects sustained tones using FFT analysis with dynamic noise floor estimation
  - Removes detected tone segments using ffmpeg while preserving voice audio
  - Minimum tone duration: 500ms (catches all typical dispatch tones)
  - Skips transcription if less than 2 seconds of voice audio remains after tone removal
  - Provides detailed logging: detected tones with frequencies, durations, and removal status
  - Significantly improves transcription quality by eliminating tone-induced hallucination phrases
  - Files modified: server/tone_detector.go, server/transcription_queue.go

- **AssemblyAI word boost support for improved transcription accuracy**
  - Added word boost/keyterms feature for AssemblyAI transcription provider
  - Allows administrators to provide a list of words or phrases to improve recognition accuracy
  - Particularly useful for: unit names, technical terms, proper names, local terminology, call signs
  - Configuration: Enter words/phrases in Admin UI (one per line) under Options → Transcription → AssemblyAI Word Boost
  - Maximum 100 terms, each up to 50 characters
  - Terms are automatically validated and filtered before being sent to AssemblyAI
  - Only visible when AssemblyAI is selected as the transcription provider
  - Files modified: server/options.go, server/transcription_provider.go, server/transcription_assemblyai.go, server/transcription_queue.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/config/config.component.ts, client/src/app/components/rdio-scanner/admin/config/options/options.component.html

- **Enhanced transcripts tab with filtering and search capabilities**
  - Added comprehensive filtering controls to the Transcripts tab in the Alerts UI
  - Filter by system: Dropdown to filter transcripts by specific radio system
  - Filter by talkgroup: Dropdown to filter transcripts by specific talkgroup (filtered by selected system)
  - Filter by date range: Date inputs to filter transcripts by "From" and "To" dates
  - Search functionality: Text search bar to find specific words or phrases within transcript text
  - Search highlighting: Matching search terms are highlighted in yellow within displayed transcripts
  - Clear filters button: Quick reset of all filter criteria
  - Real-time filtering: Filters apply immediately as selections change
  - Backend API enhancements: Added support for systemId, talkgroupId, dateFrom, dateTo, and search query parameters
  - Proper systemRef/talkgroupRef resolution: Backend correctly resolves radio reference IDs to database IDs for filtering
  - Files modified: server/api.go (TranscriptsHandler), client/src/app/components/rdio-scanner/alerts/alerts.component.ts, client/src/app/components/rdio-scanner/alerts/alerts.component.html, client/src/app/components/rdio-scanner/alerts/alerts.component.scss, client/src/app/components/rdio-scanner/alerts/alerts.service.ts

- **Whisper transcription worker optimization - single worker configuration**
  - Removed configurable worker pool size option for Whisper transcription
  - Whisper API provider (local Whisper) now always uses exactly 1 worker
  - Testing showed that using 1 worker eliminated all transcription failures
  - Multiple workers were causing race conditions and failures with local Whisper
  - Other transcription providers (Azure, Google, AssemblyAI) continue to use configurable workers
  - Worker pool size UI field removed from Admin → Options → Transcription settings
  - Files modified: server/transcription_queue.go, client/src/app/components/rdio-scanner/admin/config/options/options.component.html, client/src/app/components/rdio-scanner/admin/admin.service.ts

- **Configurable repeat alert timing for system health monitoring**
  - Added individual repeat interval settings for each alert type (Transcription Failures, Tone Detection Issues, No Audio Received)
  - Administrators can now configure how often alerts repeat when issues persist
  - Default values: 60 minutes for transcription and tone detection alerts, 30 minutes for no audio alerts
  - Configuration available in Admin → System Health → Additional Settings column for each alert type
  - Prevents alert spam by allowing customization of repeat frequency per alert category
  - Files modified: server/options.go, server/defaults.go, server/admin.go, server/system_alert.go, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.ts, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.html, client/src/app/components/rdio-scanner/admin/admin.service.ts

- **Enhanced system alerts display with intelligent grouping and management**
  - Redesigned system alerts interface with professional category-based grouping
  - Alerts are now organized by type: "No Audio Received", "Tone Detection Issues", "Transcription Failures", and "Other Alerts"
  - Each group displays alert count badge for quick overview
  - Removed technical clutter: System IDs, raw JSON data, and technical metadata hidden from display
  - Individual alert dismissal: Each alert has a dismiss button (X icon) in the header
  - Bulk dismissal: "Clear All" button for each alert group to dismiss all alerts in a category at once
  - Confirmation dialogs: Prevent accidental dismissals with clear confirmations showing alert counts
  - Success notifications: Snackbar feedback when alerts are dismissed (individual or bulk)
  - Improved visual hierarchy: Group headers with clear categorization, better spacing and organization
  - Active alerts only: Statistics and displays only show non-dismissed alerts
  - Enhanced description for No Audio monitoring: Updated to "Intelligent adaptive monitoring: Continuously analyzes historical audio patterns by time of day, learns normal activity baselines, and dynamically adjusts alert thresholds to reduce false positives while maintaining sensitivity to genuine issues"
  - Files modified: client/src/app/components/rdio-scanner/admin/system-health/system-health.component.ts, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.html, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.scss, client/src/app/components/rdio-scanner/admin/admin.service.ts

- **Purge logs and calls from admin UI with selective deletion support**
  - Added purge functionality to Admin → Tools → Purge Data section
  - **Purge All**: Delete all logs or all calls with triple confirmation (warning dialog, final confirmation, typed confirmation)
  - **Selective Delete**: Search and filter logs/calls, then select specific items for deletion
  - **Logs Management**: Search by date, level (info/warn/error), sort order; select individual items or batches
  - **Calls Management**: Search by date, system, talkgroup, sort order; select individual items or batches
  - **Selection Options**: "Select All on Page" (current 10 items), "Select All in Batch" (current 200 items), "Deselect All"
  - Pagination support: Navigate through results while maintaining selections
  - Confirmation dialogs: Requires confirmation before deleting selected items
  - Visual feedback: Selected count displayed, success/error notifications
  - Backend API: `/api/admin/purge` endpoint accepts `{type: 'calls'|'logs', ids?: number[]}` for selective or bulk deletion
  - Admin authentication required with localhost restriction (same as other admin endpoints)
  - Files modified: server/call.go, server/log.go, server/admin.go, server/main.go, client/src/app/components/rdio-scanner/admin/admin.service.ts, client/src/app/components/rdio-scanner/admin/admin.module.ts, client/src/app/components/rdio-scanner/admin/tools/purge-data/*
  - Files added: client/src/app/components/rdio-scanner/admin/tools/purge-data/purge-data.component.ts, purge-data.component.html, purge-data.component.scss

### Bug Fixes

- **Fixed handling of unknown radio IDs from Trunk Recorder**
  - Trunk Recorder sends -1 for transmissions where the radio ID could not be determined (no value over the air or control channel)
  - Previously, -1 was being converted to an unsigned integer (18446744073709551615), causing database insertion errors
  - Error message: "bigint out of range (SQLSTATE 22003)" when attempting to insert call units
  - Solution: Added validation to skip negative source IDs before converting to unsigned integers
  - Unknown transmissions (src: -1) are now gracefully ignored instead of causing database errors
  - Affects all parsing methods: Trunk Recorder srcList, generic sources/units, and unit field
  - Files modified: server/parsers.go

### Changes

- **Talkgroups with tone detection now transcribe short audio clips after tone removal**
  - Previously, calls with less than 2 seconds of audio remaining after tone removal were skipped
  - Now, if a talkgroup has tone detection enabled, short clips are transcribed regardless of remaining duration
  - This ensures important dispatch messages aren't missed even if they're brief after tones are removed
  - Applies to both the pre-queue duration check and the transcription worker check
  - Example: "RESPOND CODE 3" after tone removal might only be 1.5 seconds but is now transcribed
  - Files modified: server/controller.go, server/transcription_queue.go

- **Removed emojis from all email subjects and body content to reduce spam marking**
  - Emojis are automatically stripped from all email subjects and body text (both HTML and plain text)
  - Improves email deliverability by avoiding spam filters that flag emoji-heavy emails
  - Applies to all email types: verification, password reset, invitations, transfers, and test emails
  - Works with all email providers: SendGrid, Mailgun, and SMTP
  - Emoji removal uses comprehensive regex patterns covering all major emoji ranges
  - Files modified: server/email.go

- **Opus codec is now the default for new audio recordings**
  - Changed default from M4A/AAC to Opus codec for 50% storage savings
  - Provides superior voice quality at lower bitrates (16 kbps Opus vs 32 kbps AAC)
  - Can be disabled in `thinline-radio.ini` by setting `opus = false` to revert to M4A/AAC
  - Only affects NEW calls - existing calls remain unchanged
  - Migration tool remains optional (set `opus_migration = true` in INI to convert existing audio)
  - Browser and mobile app compatibility: Chrome/Edge/Firefox/Safari 14+, Android 5.0+, iOS 11+
  - Files modified: server/config.go

### Bug Fixes

- **Fixed playback sort order and date filtering behavior**
  - Fixed inconsistent behavior when selecting a specific date in playback mode
  - When a date is selected, calls now always start from that date forward (>= selected date)
  - Sort order now correctly controls display order: "Newest First" shows most recent calls first (DESC), "Oldest First" shows oldest calls first (ASC)
  - Previously, "Newest First" with a selected date would show calls before the selected date (backwards in time)
  - Now both sort orders show calls from the selected date forward, just in different order
  - Mobile app: Fixed reversed sort order labels that displayed "Newest First" when actually showing oldest first
  - Improves intuitive behavior: selecting a date means "show me calls from this point forward"
  - Files modified: server/call.go, ThinlineRadio-Mobile/lib/screens/playback/playback_screen.dart

- **Fixed foreign key constraint violation when creating pre-alerts for tone detection**
  - Fixed "ERROR: insert or update on table 'alerts' violates foreign key constraint" error
  - Pre-alerts are now instant notifications only and are not saved to the database
  - Removed unnecessary database lookups and insert operations for pre-alerts
  - Pre-alerts now send immediately when tones are detected without waiting for call to be saved
  - Improves pre-alert delivery speed and eliminates race condition errors
  - Files modified: server/alert_engine.go, server/controller.go

- **Fixed authorization error when dismissing system alerts from admin UI**
  - Fixed "API unauthorized" error when clicking "Clear All" or individual dismiss buttons in System Health
  - Updated alert dismissal to use admin token authentication instead of WebSocket client authentication
  - Added POST handler to `/admin/systemhealth` endpoint for dismissing alerts

- **Fixed pending tones never attaching to voice calls due to timestamp mismatch**
  - Critical fix: Pending tone timestamps were using processing time instead of actual call transmission time
  - This caused voice calls to be incorrectly rejected as "came before pending tones" even when they came after
  - Example: Tone call at 12:00:00.000, processed and stored at 12:00:01.200, voice call at 12:00:00.500 would be rejected
  - Now uses `call.Timestamp` (radio transmission time) instead of `time.Now()` (processing time) for pending tones
  - Ensures timestamp comparisons accurately reflect the actual sequence of radio transmissions
  - Fixes issue where pending tones would lock/unlock properly but never attach to any voice calls
  - Files modified: server/controller.go (storePendingTones function)
  - Allows administrators to dismiss individual alerts or bulk dismiss alert groups
  - Files modified: server/admin.go, client/src/app/components/rdio-scanner/admin/admin.service.ts

- **Fixed UI text cutoff issues in system health settings**
  - Fixed "Repeat Interval" label text being cut off on Transcription Failures and Tone Detection Issues rows
  - Increased field width from 140px to 160px for repeat interval dropdowns
  - Improved label wrapper CSS to allow text to wrap and display fully
  - Files modified: client/src/app/components/rdio-scanner/admin/system-health/system-health.component.html, client/src/app/components/rdio-scanner/admin/system-health/system-health.component.scss

- **Fixed critical data integrity bug with keyword lists and user alert preferences**
  - Fixed destructive bug where keyword lists and user alert preferences were deleted and recreated on ANY admin config save
  - Root cause: Admin config handler was ignoring the `isFullImport` flag and processing keyword lists/preferences deletions on all saves
  - Previously, editing unrelated settings (systems, talkgroups, etc.) would delete ALL keyword lists and recreate them with new IDs
  - This caused user alert preferences to reference non-existent keyword list IDs, breaking keyword-based alerts
  - PostgreSQL auto-increment sequences caused IDs to jump (e.g., 41-44 → 53-56), orphaning existing user references
  - Now keyword lists and user alert preferences are ONLY processed during explicit full config imports (with `X-Full-Import: true` header)
  - Normal admin saves no longer touch keyword lists or user alert preferences, maintaining data integrity
  - Added automatic migration on server startup to repair existing orphaned keyword list ID references
  - Migration detects orphaned IDs and maps them to current keyword lists by position (maintains user selections)
  - Migration runs once automatically and tracks completion to avoid re-running
  - This matches the protection pattern already correctly implemented for users (which properly checked `isFullImport`)
  - Files modified: server/admin.go (lines 1246-1299 and 1302-1377), server/fix_keyword_list_ids.go, server/database.go
  - Prevents hundreds of users from losing their alert preferences when administrators make routine config changes

## Version 7.0 Beta 7 - Released TBD

### New Features

- **Opus audio codec support for 50% storage savings**
  - Implemented Opus audio encoding as an alternative to M4A/AAC format
  - Provides 50% storage reduction (16 kbps Opus vs 32 kbps AAC) with same or better voice quality
  - Opus is specifically optimized for voice/dispatch audio with superior low-bitrate performance
  - Storage savings: ~240 KB per minute (M4A) → ~120 KB per minute (Opus)
  - Bitrate: 32 kbps AAC → 16 kbps Opus (50% reduction)
  - Format: M4A container → OGG container with Opus codec
  - Voice-optimized encoding settings (`-application voip`, variable bitrate, max compression)
  - Configurable via `thinline-radio.ini`: `opus = true/false` (default: false for backward compatibility in Beta 7)
  - **Note:** Opus will become the default codec in Beta 8 (M4A/AAC will be deprecated)
  - Only affects NEW calls when enabled - existing calls remain unchanged until migration
  - Browser compatibility: Chrome/Edge/Firefox/Safari 14+ all support Opus natively
  - Mobile app compatibility: Android 5.0+ (99% of devices), iOS 11+ (99% of devices)
  - Web client: No changes needed - browsers automatically decode Opus via AudioContext
  - Mobile app: Added Opus/OGG format detection with magic byte checking (`OggS` header, `OpusHead` marker)
  - Files modified: server/ffmpeg.go, server/tone_detector.go, server/debug_logger.go, server/config.go, server/main.go, server/command.go, ThinlineRadio-Mobile/lib/services/audio_service.dart
  - Files added: server/migrate_to_opus.go, OPUS_IMPLEMENTATION.md, OPUS_CONFIGURATION.md, OPUS_MIGRATION.md

- **Opus migration tool for converting existing audio**
  - Database migration tool to convert all existing M4A/AAC/MP3 calls to Opus format
  - Command-line tool: `./thinline-radio -migrate_to_opus`
  - Batch processing with configurable batch size (default: 100 calls per batch)
  - Dry run mode: `-migrate_dry_run` flag to preview migration without making changes
  - Progress tracking with ETA estimates (~0.5 seconds per call processing time)
  - Error handling and retry logic for failed conversions
  - Statistics and savings reporting (shows total calls, converted count, size reduction)
  - FFmpeg Opus support verification before migration starts
  - Safe to restart - already-converted calls are skipped on re-run
  - Requires server to be stopped (migration runs on startup, then exits)
  - Configuration: `opus_migration = true` in INI file (set back to false after migration)
  - Files added: server/migrate_to_opus.go
  - Documentation: Comprehensive migration guide in OPUS_MIGRATION.md

**Migration Process:**
  - **Prerequisites:** Backup database, ensure FFmpeg has libopus support, stop server
  - **Step 1 - Dry Run:** `./thinline-radio -migrate_to_opus -migrate_dry_run` to preview changes without modifying database
  - **Step 2 - Migration:** `./thinline-radio -migrate_to_opus` to convert all existing audio files
  - **Custom Batch Size:** Use `-migrate_batch_size=50` for smaller batches (less memory) or `-migrate_batch_size=500` for larger batches (faster)
  - **Step 3 - Reclaim Space:** After migration, run `psql -d thinline -c "VACUUM FULL calls;"` to reclaim PostgreSQL disk space
  - **Step 4 - Verify:** Check migration with SQL query: `SELECT "audioMime", COUNT(*) FROM "calls" GROUP BY "audioMime";`
  - **Timeline:** ~15 min for 2,000 calls, ~45 min for 5,000 calls, ~3.5 hours for 25,000 calls
  - **Rollback:** Restore from database backup if needed (migration is one-way conversion)
  - **Important:** Update mobile app first and wait for 90%+ user adoption before migrating existing calls

### Bug Fixes

- **Fixed keyword alerts not respecting alertEnabled preference**
  - Fixed critical bug where keyword alerts were sent to users even when they had disabled alerts for a system/talkgroup
  - Root cause: Keyword alert query was only checking `keywordAlerts = true` but missing the `alertEnabled = true` check
  - Tone alerts correctly checked both `alertEnabled = true AND toneAlerts = true`, but keyword alerts were only checking `keywordAlerts = true`
  - Now keyword alerts properly check `alertEnabled = true AND keywordAlerts = true` to match tone alert behavior
  - Users who disable alerts for a specific system/talkgroup will no longer receive keyword alerts for that combination
  - Alert preferences remain per-system/talkgroup - users can have different alert settings for different systems/talkgroups
  - Files modified: server/transcription_queue.go
  - Addresses issue where users reported receiving keyword alerts despite having all alerts disabled

## Version 7.0 Beta 6 - Released January 10, 2026

### Bug Fixes

- **Fixed invitation codes not working for user registration**
  - Fixed `ValidateAccessCodeHandler` checking for incorrect status: was checking for "active" but invitations are created with "pending" status
  - Fixed `ValidateAccessCodeHandler` incorrectly treating unused invitations as used: database stores usedAt as 0 (not NULL), so added check for > 0
  - Fixed registration form not appearing when clicking email invitation link: auth-screen component wasn't setting `codeValidated = true` after successful validation
  - Users can now successfully register using invitation codes sent via email
  - Added comprehensive logging throughout invitation validation flow for easier debugging
  - Files modified: server/api.go, client/src/app/components/rdio-scanner/auth-screen/auth-screen.component.ts, client/src/app/components/rdio-scanner/user-registration/user-registration.component.ts
  - Addresses issue where fresh invitation codes were incorrectly reported as "already used"

## Version 7.0 Beta 5 - Released January 10, 2026

### New Features

- **Custom prompt support for Whisper transcription**
  - Added prompt field in Admin UI transcription settings (visible for Whisper API provider)
  - Administrators can now provide custom prompts to guide transcription with domain-specific terminology
  - Supports radio codes, phonetic alphabet, unit designations, medical terminology, and formatting preferences
  - Full backend support passing prompts through transcription queue to Whisper service
  - Switched Whisper implementation to OpenAI's official whisper library for native prompt support
  - Added hallucination prevention settings (condition_on_previous_text=False, compression_ratio_threshold, etc.)
  - Tested radio dispatch prompt achieving ~95% accuracy included in Whisper repository documentation
  - Compatible with both local Whisper installations and OpenAI API endpoints
  - Files modified: server/options.go, server/defaults.go, server/transcription_queue.go, server/transcription_whisper_api.go, client admin UI components, whisper service

### Changes

- **Major tone detection improvements for analog conventional channels**
  - Implemented dynamic noise floor estimation using 20th percentile method for adaptive thresholding
  - Added parabolic peak interpolation for sub-bin frequency accuracy (improved from ±3.9 Hz to ±0.5 Hz)
  - Implemented force-split detection with lookahead confirmation to prevent false merges of distinct tones
  - Added bandpass filtering (200-3000 Hz) and dynamic audio normalization in ffmpeg preprocessing
  - Increased frequency merging tolerance from ±15 Hz to ±20 Hz to handle analog channel drift and Doppler effects
  - Dual gating system: frames must pass both global threshold (-28 dB) and SNR above noise floor (+6 dB)
  - Lowered base magnitude threshold from 0.05 to 0.02 (safe due to improved noise gating)
  - Frequency history tracking for better handling of slowly-drifting tones on analog channels
  - Significantly improves detection reliability on analog conventional channels with varying noise levels
  - **Note**: Tone detection feature is still in BETA - these improvements are based on user reports but have not been fully tested on analog channels by the development team (our systems are all digital)
  - Techniques and algorithms inspired by icad_tone_detection project by thegreatcodeholio (Apache 2.0 License)
  - GitHub: https://github.com/thegreatcodeholio/icad_tone_detection
  - Special thanks to thegreatcodeholio for developing icad_tone_detection and providing guidance
  - Files modified: server/tone_detector.go
  - Addresses community reports of poor tone detection performance on analog conventional channels
  - Community testing and feedback welcome to further refine analog channel detection

- **Whisper service improvements**
  - Renamed `whisper.py` to `whisper_server.py` to avoid Python import conflicts
  - Updated dependencies from `transformers` to `openai-whisper` for better prompt support and stability
  - Added proper hallucination detection and prevention mechanisms
  - Improved transcription quality for short audio clips and radio traffic

### Bug Fixes

- **Fixed template compilation error in main component**
  - Removed reference to non-existent `talkgroupId` property in previousCall display template
  - Fixed TypeScript compilation error that prevented client build
  - Files modified: client/src/app/components/rdio-scanner/main/main.component.html

- **Fixed talker alias ingestion not working**
  - Both ParseMultipartContent and ParseTrunkRecorderMeta now properly ingest talker aliases from uploaded calls
  - Added parsing of "tag" field from "sources" and "srcList" arrays in call metadata
  - Tag/alias information is now extracted and stored in call.Meta.UnitLabels
  - Existing controller infrastructure automatically adds/updates unit aliases in the database
  - Fixes issue where trunk-recorder and other upload agents could not provide unit alias information
  - Unit aliases now properly populate and persist in the units database table
  - Files modified: server/parsers.go
  - Thanks to community report for identifying the missing alias ingestion functionality

- **Fixed talkgroup sorting not persisting after save**
  - Fixed bug where manually sorted talkgroups would randomly revert to alphabetical order
  - Root cause: When SortTalkgroups option was enabled, code was modifying the actual talkgroup Order field in the database during config retrieval
  - Talkgroup Order values were being overwritten every time config was sent to clients (on connect, refresh, etc.)
  - Changed behavior: SortTalkgroups option now only affects display order without modifying database values
  - When SortTalkgroups is disabled (default): Custom sort order from admin panel is respected and persisted
  - When SortTalkgroups is enabled: Displays alphabetically by label without changing stored Order values
  - Manual talkgroup sorting in admin panel now properly persists across server restarts and client connections
  - Files modified: server/system.go

- **Added admin-configurable default tag colors**
  - Administrators can now set default colors for tags in the admin panel
  - Color priority hierarchy: User settings > Admin defaults > Hardcoded defaults > White
  - Users can still override admin-set colors in their personal settings
  - Admin colors are stored in the database and synced to all clients
  - Color picker in admin panel provides 9 predefined color options
  - Files modified: server/tag.go, server/migrations.go, server/database.go, client/src/app/components/rdio-scanner/admin/config/tags/, client/src/app/components/rdio-scanner/tag-color.service.ts, ThinlineRadio-Mobile/lib/services/tag_color_service.dart

- **Fixed P25 Phase II simulcast patch calls being dropped**
  - Fixed critical bug where Harris P25 Phase II patched dispatch calls were silently dropped
  - Issue: When dispatcher creates simulcast patch (TGID 64501-64599), system patches multiple talkgroups together (e.g., 1003, 6001)
  - Previous behavior: Call with patch TGID 64501 was dropped because 64501 doesn't exist in configured talkgroups
  - New behavior: System now checks patched talkgroups array and uses first valid configured talkgroup as primary
  - Call is now correctly associated with actual operational talkgroup (e.g., 1003) instead of temporary patch ID
  - Original patch TGID is preserved in patches array for search/display purposes
  - Eliminates need to manually add all 99 potential patch TGIDs (64501-64599) as workaround
  - All priority/emergency dispatch calls now properly recorded and displayed
  - Patched talkgroups are validated against blacklists to honor system restrictions
  - Three strategic checkpoints added throughout call ingestion process:
    1. Early check after initial talkgroup lookup
    2. Re-check after auto-populate creates new systems/talkgroups
    3. Final check before call write to prevent dropping valid patched calls
  - Compatible with Trunk Recorder's `patched_talkgroups` field format
  - Existing livefeed patch display logic now works correctly since calls no longer dropped
  - Files modified: server/controller.go
  - Thanks to user report for detailed analysis of Harris P25 patch behavior

## Version 7.0 Beta 4 - Released January 3, 2026

### Bug Fixes & Improvements

- **Fixed talker alias ingestion not working**
  - Both ParseMultipartContent and ParseTrunkRecorderMeta now properly ingest talker aliases from uploaded calls
  - Added parsing of "tag" field from "sources" and "srcList" arrays in call metadata
  - Tag/alias information is now extracted and stored in call.Meta.UnitLabels
  - Existing controller infrastructure automatically adds/updates unit aliases in the database
  - Fixes issue where trunk-recorder and other upload agents could not provide unit alias information
  - Unit aliases now properly populate and persist in the units database table
  - Files modified: server/parsers.go
  - Thanks to community report for identifying the missing alias ingestion functionality

- **Fixed talkgroup sorting not persisting after save**
  - Fixed bug where manually sorted talkgroups would randomly revert to alphabetical order
  - Root cause: When SortTalkgroups option was enabled, code was modifying the actual talkgroup Order field in the database during config retrieval
  - Talkgroup Order values were being overwritten every time config was sent to clients (on connect, refresh, etc.)
  - Changed behavior: SortTalkgroups option now only affects display order without modifying database values
  - When SortTalkgroups is disabled (default): Custom sort order from admin panel is respected and persisted
  - When SortTalkgroups is enabled: Displays alphabetically by label without changing stored Order values
  - Manual talkgroup sorting in admin panel now properly persists across server restarts and client connections
  - Files modified: server/system.go

- **Added admin-configurable default tag colors**
  - Administrators can now set default colors for tags in the admin panel
  - Color priority hierarchy: User settings > Admin defaults > Hardcoded defaults > White
  - Users can still override admin-set colors in their personal settings
  - Admin colors are stored in the database and synced to all clients
  - Color picker in admin panel provides 9 predefined color options
  - Files modified: server/tag.go, server/migrations.go, server/database.go, client/src/app/components/rdio-scanner/admin/config/tags/, client/src/app/components/rdio-scanner/tag-color.service.ts, ThinlineRadio-Mobile/lib/services/tag_color_service.dart

- **Fixed P25 Phase II simulcast patch calls being dropped**
  - Fixed critical bug where Harris P25 Phase II patched dispatch calls were silently dropped
  - Issue: When dispatcher creates simulcast patch (TGID 64501-64599), system patches multiple talkgroups together (e.g., 1003, 6001)
  - Previous behavior: Call with patch TGID 64501 was dropped because 64501 doesn't exist in configured talkgroups
  - New behavior: System now checks patched talkgroups array and uses first valid configured talkgroup as primary
  - Call is now correctly associated with actual operational talkgroup (e.g., 1003) instead of temporary patch ID
  - Original patch TGID is preserved in patches array for search/display purposes
  - Eliminates need to manually add all 99 potential patch TGIDs (64501-64599) as workaround
  - All priority/emergency dispatch calls now properly recorded and displayed
  - Patched talkgroups are validated against blacklists to honor system restrictions
  - Three strategic checkpoints added throughout call ingestion process:
    1. Early check after initial talkgroup lookup
    2. Re-check after auto-populate creates new systems/talkgroups
    3. Final check before call write to prevent dropping valid patched calls
  - Compatible with Trunk Recorder's `patched_talkgroups` field format
  - Existing livefeed patch display logic now works correctly since calls no longer dropped
  - Files modified: server/controller.go
  - Thanks to user report for detailed analysis of Harris P25 patch behavior

## Version 7.0 Beta 4 - Released January 3, 2026

### Bug Fixes & Improvements

- **Fixed email case sensitivity causing duplicate accounts and login issues**
  - Emails are now normalized to lowercase during registration and login
  - Users can log in with any capitalization (user@email.com, USER@email.com, User@Email.com all work)
  - Prevents duplicate accounts with same email but different capitalization
  - Added startup check that creates `duplicate_emails.log` if existing duplicates are found
  - Log file provides detailed information about duplicate accounts for manual resolution
  - Backwards compatible: existing accounts continue to work, duplicates logged for manual cleanup
  - Files modified: server/validation.go, server/user.go, server/api.go, server/admin.go, server/controller.go
  - Files added: server/duplicate_email_check.go

- **Fixed Docker image not reading environment variables for database configuration**
  - Added `docker-entrypoint.sh` script to properly convert environment variables to command-line flags
  - Docker image now correctly accepts DB_HOST, DB_PORT, DB_NAME, DB_USER, DB_PASS environment variables
  - Required environment variables are validated on startup with helpful error messages
  - Supports optional configuration: LISTEN, SSL_LISTEN, SSL_CERT_FILE, SSL_KEY_FILE, SSL_AUTO_CERT, BASE_DIR
  - Fixes "connection refused" and "database: failed to connect to host=localhost" errors when using Docker
  - Files added: docker-entrypoint.sh
  - Files modified: Dockerfile

- **Fixed Apache reverse proxy causing mixed content errors with HTTPS**
  - Updated example Apache configuration to properly pass X-Forwarded-Proto header
  - Server now correctly detects HTTPS when behind SSL-terminating proxy
  - Fixes blank page at root URL while /index.html worked
  - Fixes base href being set to http:// instead of https:// causing CSS/JS to fail loading
  - Files modified: docs/examples/apache/.htaccess

- **Fixed Whisper transcription connection failures**
  - Implemented automatic retry logic with exponential backoff (up to 3 retries)
  - Enhanced HTTP connection pooling with proper timeout and keep-alive settings
  - Added connection pool configuration: 100 max idle connections, 20 max per host
  - Configured proper timeouts: 30s connection, 30s response headers, 90s idle
  - Improved error detection and logging for connection-related failures
  - Retry delays: 1s, 2s, 4s with automatic retry on transient network errors
  - Added detailed troubleshooting documentation (docs/WHISPER-TROUBLESHOOTING.md)
  - Fixes errors: "connection forcibly closed", "EOF", "wsarecv" network errors
  - Files modified: server/transcription_whisper_api.go, server/transcription_queue.go

- **Fixed dirwatch validation failure for default and dsdplus types**
  - Fixed critical bug where dirwatch configurations with `systemId` and `talkgroupId` would fail validation with "no talkgroup" error
  - Root cause: `ingestDefault()` and `ingestDSDPlus()` only set `call.Meta.*` fields, but `call.IsValid()` checks top-level `call.SystemId` and `call.TalkgroupId` fields
  - Now correctly sets both Meta fields and top-level fields when dirwatch config has systemId/talkgroupId
  - Includes overflow protection for 32-bit systems
  - Affects: dirwatch type "default" and "dsdplus" (trunk-recorder and sdr-trunk were not affected)
  - Files modified: server/dirwatch.go
  - Thanks to Dustin Holbrook for detailed bug report and analysis

- **Fixed talkgroup sorting persistence issue**
  - Fixed bug where talkgroup order would randomly revert after saving
  - Root cause: Display used sorted getter but underlying FormArray order wasn't updated during drag-and-drop
  - Now properly reorders the FormArray itself when dragging talkgroups, ensuring sort persists on save
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.ts

- **Fixed talkgroup access control not being enforced**
  - Fixed critical bug where group/user talkgroup restrictions were ignored - users could see all talkgroups in a system
  - Two separate issues fixed:
    1. Call filtering: `controller.userHasAccess()` now checks group talkgroup access, not just system access
    2. Config filtering: `systems.GetScopedSystems()` now filters talkgroups based on group restrictions
  - Group permissions establish baseline, user permissions can further restrict
  - Files modified: server/controller.go, server/system.go

- **Added "Sort A-Z" button for talkgroups**
  - New button to alphabetically sort all talkgroups in a system with one click
  - Properly updates both order values and FormArray ordering for persistence
  - Button disabled when no talkgroups exist
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/system/system.component.html, system.component.ts

- **Added toggle Select/Unselect All button for talkgroups in user groups**
  - Button dynamically changes between "Select All Talkgroups" and "Unselect All Talkgroups" based on current state
  - Icon updates accordingly (select_all vs deselect)
  - Provides one-click selection/deselection of all talkgroups when configuring group access
  - Files modified: client/src/app/components/rdio-scanner/admin/config/user-groups/user-groups.component.html, user-groups.component.ts

- **Added descriptive validation error messages in systems config**
  - Error messages now display next to red (!) icons showing exactly what's wrong
  - System-level errors: "Label required", "System ID required", "Duplicate system ID", "X invalid talkgroups", etc.
  - Talkgroup errors: "ID required", "Duplicate ID", "Label required", "Name required", "Group required", "Tag required"
  - Only shows specific validation errors, no generic messages
  - Files modified: client/src/app/components/rdio-scanner/admin/config/systems/systems.component.html, systems.component.ts, system/system.component.html, system/system.component.ts

- **Enhanced API call upload logging and diagnostics**
  - Added detailed stack trace logging for incomplete call data uploads
  - Now logs all call metadata when SDRTrunk or other sources send incomplete data
  - Includes: SystemId, TalkgroupId, Audio length, Timestamp, SiteRef, Frequency, Units, Patches
  - Also logs remote address and User-Agent for troubleshooting connection issues
  - Test connections now explicitly logged with test connection indicator
  - Example incomplete data log:
    ```
    api: INCOMPLETE CALL DATA RECEIVED:
      Error: no talkgroup
      SystemId: 12345
      TalkgroupId: 0
      Audio Length: 45632 bytes
      Timestamp: 2025-01-03 12:34:56
      SiteRef: 1
      Frequency: 851025000
      Remote Address: 192.168.1.100:54321
      User-Agent: SDRTrunk/0.6.0
    ```

- **Enhanced API key logging and diagnostics**
  - Added detailed logging when API keys are loaded on server startup
  - Now shows total count, enabled count, and disabled count
  - Added logging when API keys are saved: `Apikeys.Write: successfully saved X API keys to database`
  - Displays warning message when no API keys are found (upload sources won't be able to connect)
  - Example log: `Apikeys.Read: loaded 3 total API keys (2 enabled, 1 disabled)`
  - **Note**: API keys do NOT have foreign key cascade constraints, so they will NOT be automatically deleted when other data changes
  - **API keys ARE persisted to database** - they are saved via INSERT/UPDATE statements and loaded on every server restart
  
- **Enhanced device token logging and diagnostics**
  - Added detailed logging when device tokens are loaded on server startup
  - Now shows total token count and number of users with registered devices
  - Displays warning message when no tokens are found (helpful for troubleshooting)
  - Added deletion logging to track when and why device tokens are removed
  - Example logs: `DeviceTokens.Load: loaded 15 total device tokens for 8 users`
  
- **Device Token Cascade Delete Documentation**
  - **IMPORTANT**: Device tokens are automatically deleted when a user account is deleted
  - This is enforced by a foreign key constraint: `ON DELETE CASCADE`
  - If users report losing device tokens after server restart/update, possible causes:
    1. User accounts were deleted or modified during maintenance
    2. Database was restored from a backup that didn't include device tokens
    3. Connected to wrong database instance (test vs production)
  - Device tokens must be re-registered by users in the mobile app after such events
  - Server logs will now clearly show: `DeviceTokens.Load: WARNING - No device tokens found in database`

## Version 7.0 Beta 3 - January 2, 2025

### User Registration Improvements
- **Simplified registration mode settings**
  - Removed confusing "Enable User Registration" toggle (now always enabled)
  - Replaced "Enable Public Registration" with clear "Registration Mode" dropdown
  - Two modes: "Invite Only" (requires code) or "Public Registration" (anyone can sign up)
  - "Public Registration" option automatically disabled until a Public Registration Group is created
  - Context-sensitive hints explain what each mode does

- **Enhanced invite-only security**
  - Users must validate their invitation/registration code BEFORE seeing the form
  - Code validation gateway prevents unauthorized form access
  - Yellow notice displays: "Registration is by invitation only"
  - After successful validation, green success message: "Invite Code Validated, Please Fill Out the Form"
  - All public group information (pricing, channels) hidden in invite-only mode
  - No API calls made for public data when in invite-only mode

- **New backend endpoints**
  - `/api/registration-settings` - Returns current registration mode (public/invite-only)
  - `/api/user/validate-access-code` - Validates invitation or registration codes before form access
  - Validates both invitation codes and registration codes
  - Checks expiration, usage status, and activation status
  - Returns group information upon successful validation

- **Improved user experience**
  - Default registration mode is now "Invite Only" (more secure)
  - Clear error messages for invalid or expired codes
  - Pre-fills email if provided in invitation
  - Seamless flow from code validation to form completion
  - Works on both main registration page and auth screen

- **Files modified**
  - Frontend: auth-screen component, user-registration component
  - Backend: api.go, main.go, options.go, defaults.go

### Docker Support (UNTESTED)
- **Complete Docker deployment solution added**
  - Multi-stage Dockerfile for optimized builds (Node.js → Go → Alpine)
  - docker-compose.yml with PostgreSQL 16 orchestration
  - Automatic FFmpeg installation for audio processing
  - Non-root user (UID 1000) for security
  - Health checks and automatic restarts
  - Volume persistence for data (postgres, audio files, logs)
  - Environment variable configuration via .env file
  - Support for all ThinLine Radio features (transcription, email, SSL, billing)

- **Docker Compose variants**
  - docker-compose.prod.yml: Production-optimized configuration
  - docker-compose.dev.yml: Development configuration with Adminer

- **Helper scripts**
  - docker-deploy.sh: Interactive deployment wizard
  - docker-test.sh: Automated test suite (15 tests)

- **Comprehensive documentation**
  - DOCKER.md: Quick start guide (5-minute setup)
  - docker/README.md: Complete deployment guide (~50 KB)
  - docker/TROUBLESHOOTING.md: Troubleshooting guide with 10+ scenarios
  - docker/config/README.md: SSL, transcription, and secrets configuration
  - docker/init-db/README.md: Database initialization guide
  - DOCKER-IMPLEMENTATION.md: Technical implementation details
  - DOCKER-CHECKLIST.md: Step-by-step deployment checklist

- **CI/CD integration**
  - GitHub Actions workflow for automated Docker Hub publishing
  - Multi-platform builds (linux/amd64, linux/arm64)
  - Security scanning with Trivy

- **Database initialization**
  - Example custom indexes for performance optimization
  - Support for custom SQL scripts on first startup

- **Updated files**
  - .gitignore: Added Docker-specific exclusions
  - README.md: Added Docker quick start section

⚠️ **IMPORTANT NOTE**: This Docker implementation is **UNTESTED** and provided as-is. While comprehensive documentation and automated tests are included, the solution has not been tested in a live environment. Users should test thoroughly in development before deploying to production.

### Scanner Customization Mode
- **New full-screen customization interface for scanner layout**
  - Accessible via floating "Customize Layout" button (dashboard_customize icon)
  - Modern blue color scheme (#64b5f6) with high contrast for better visibility
  - Full-screen modal overlay with organized control sections
  - All preferences automatically saved to localStorage

- **Layout mode toggle**
  - **Horizontal (Side-by-Side)**: Scanner and alerts panel displayed side-by-side
  - **Vertical (Stacked)**: Scanner on top, alerts panel below, centered on screen
  - Perfect for different screen sizes and user preferences

- **Panel positioning controls**
  - Swap panels button to change which side scanner/alerts appear on (horizontal mode)
  - Improved button styling with accent color for better visibility

- **Dynamic panel width adjustment**
  - Scanner width: Adjustable from 400px to 800px with live slider
  - Alerts width: Adjustable from 300px to 600px with live slider
  - Fixed alerts width slider to actually apply changes
  - In vertical mode, both panels use full width (up to 800px max)

- **Button visibility customization**
  - Click any control button in edit mode to show/hide it
  - Hidden buttons display with dashed border and "eye-off" icon
  - Visible buttons show with solid styling and "eye" icon
  - All 12 control buttons customizable: Live Feed, Pause, Replay Last, Skip Next, Avoid, Favorite, Hold System, Hold Talkgroup, Playback, Alerts, Settings, Channel Select

- **Live preview mode**
  - Preview button in edit header to see changes in real-time
  - Dark overlay completely disappears in preview mode
  - Control panel hides, showing only the top bar with controls
  - Smooth transitions between edit and preview states

- **Persistent preferences**
  - Layout mode (horizontal/vertical)
  - Panel positions and widths
  - Button visibility states
  - All saved to localStorage for consistent experience
  - Reset button to restore default settings

### Alerts Panel Enhancements
- **Conditional alerts display based on transcription settings**
  - Alerts button and Recent Alerts panel automatically hidden when transcription is disabled in admin settings
  - Server now sends `transcriptionEnabled` flag via WebSocket configuration
  - Scanner layout automatically centers when alerts panel is hidden

- **User-controlled alerts panel visibility**
  - New hide/show button in alerts panel header (eyeball icon instead of X)
  - Floating "Show Alerts" button appears when panel is hidden
  - Preference saved to localStorage

### User Registration & Authentication
- **Unified invite/registration code experience**
  - Merged separate "Invitation Code" and "Registration Code" fields into single "Invite Code" field
  - Backend intelligently determines code type (invitation vs registration)
  - Maintains backward compatibility with existing invitation and registration systems
  - Clearer user experience with single field instead of confusing dual fields
  - Icon changed from key to mail icon for better representation

- **Fixed sign-up page scroll issue**
  - Changed auth screen alignment from center to flex-start
  - Added padding-top to allow scrolling when content exceeds viewport
  - Improves accessibility on smaller screens

### Branding & UI Enhancements
- **Browser tab titles now show branding**
  - Main scanner page shows: `TLR-{Branding}` (or `TLR-ThinLine Radio` if no branding configured)
  - Admin page shows: `Admin-{Branding}` (or `Admin-TLR` if no branding configured)
  - Dynamically updates based on configured branding in options
  - Makes it easier to identify multiple instances in browser tabs

- **Favicon now uses email logo**
  - Favicon automatically uses uploaded email logo if available
  - Falls back to default ThinLine Radio icon if no logo uploaded
  - Applies to all icon sizes (16x16, 32x32, 192x192)
  - Provides consistent branding across browser tab and bookmarks

### User Groups - System Access & Delays UI Improvements
- **Simplified system/talkgroup selection interface**
  - Removed confusing "Enable talkgroup-level selection" checkbox toggle
  - System access now always shows talkgroup options when a system is selected
  - Cleaner, more intuitive UI with single workflow instead of two modes
  - Talkgroups populate immediately upon system selection (no more double-clicking required)

- **Fixed talkgroup selection not populating**
  - Added `(ngModelChange)` event handlers to trigger Angular change detection
  - System selection now immediately displays available talkgroups
  - Fixed same issue in talkgroup delay configuration section
  - Corrected property names (`systemRef` instead of `system.id`, `talkgroupRef` instead of `talkgroup.id`)


### Downstreams - Name Field
- **Added optional name field to downstreams**
  - Give friendly names to downstream instances (e.g., "Backup Server", "Secondary Instance")
  - Expansion panel header now shows: "Name - URL" or just "URL" if no name provided
  - Backend: Added `name` column to `downstreams` table with automatic migration
  - Frontend: New text input field in downstream configuration form
  - Makes it easier to identify and manage multiple downstream connections

### System Health Dashboard - Configurable Thresholds
- **Added configurable tone detection issue threshold**
  - Tone detection monitoring threshold is now configurable (default: 5 calls)
  - Previously hardcoded to 5 calls; now adjustable in system health dashboard settings
  - Alerts trigger when a talkgroup with tone detection enabled has threshold number of calls with no tones detected in 24 hours
  - Backend: Added `ToneDetectionIssueThreshold` field to `Options` struct
  - Backend: New API endpoint `/api/admin/tone-detection-issue-threshold` for getting/setting threshold
  - Frontend: New setting in system health dashboard with inline editing capability
  - Consistent with existing transcription failure threshold configuration

- **Enhanced system health settings section**
  - System health dashboard now includes three configurable settings:
    - Transcription Failure Threshold (alerts when failures exceed count in 24 hours)
    - Tone Detection Issue Threshold (alerts when talkgroups have calls with no tones)
    - Alert Retention Days (how long system alerts are kept before deletion)
  - All settings support inline editing with save/cancel buttons
  - Settings automatically reload after changes to reflect new values

### Tone Detection & Transcription Optimization
- **Tone detection now runs BEFORE transcription decision** - Major optimization to prevent wasting API calls
  - Tone detection completes first (typically 100-500ms), then decides whether to queue transcription
  - Calculates remaining audio duration after tone removal before sending to transcription API
  - Skips transcription if remaining audio < 2 seconds (likely tone-only, no voice content)
  - Saves significant API costs by avoiding transcription of calls that are 85%+ tones
  - Example: 8.1s of tones in 9.5s audio = 1.4s remaining → transcription skipped

- **Fixed tone duration logic** - Now respects user-configured min/max durations
  - Removed hardcoded tone duration thresholds (e.g., "Long tones > 3 seconds")
  - Now properly uses `MinDuration` and `MaxDuration` from tone set configuration for A-tones, B-tones, and Long-tones
  - Added `ToneType` field to track which type was matched ("A", "B", "Long")
  - More accurate tone detection based on user's actual pager settings

- **Enhanced tone removal before transcription** - Prevents Whisper hallucinations
  - Tones are removed from audio file before sending to transcription API
  - Eliminates transcribed artifacts like "BEEP", "BOOP", "doot doot", etc.
  - Uses ffmpeg `atrim` and `concat` filters to surgically remove tone segments
  - Preserves voice content while eliminating tone interference

### Pre-Alert System
- **Immediate pre-alert notifications** - Users notified as soon as tones are detected
  - Pre-alerts sent instantly when tones match a tone set (before transcription starts)
  - Allows users to tune in faster without waiting for transcription to complete
  - Pre-alert notification format: `TONE SET Tones Detected @ 3:04 PM` (includes timestamp in 12-hour format)
  - Separate alert type (`pre-alert`) created in database for tracking
  - Full tone alert sent later after transcription confirms voice content

### Pending Tone Management
- **Fixed unrelated tone sequences merging** - Prevents incorrect tone attachments
  - Added `Locked` field to pending tone sequences
  - Pending tones are locked when voice call starts transcription
  - New tone-only calls cannot merge with locked pending tones (stored in "next" slot instead)
  - Prevents race condition where unrelated tones merge during slow transcription

- **Added age check for pending tone merging** - Prevents stale tone combinations
  - Reduced pending tone timeout from 5 minutes to 2 minutes
  - New tone-only calls check age of existing pending tones before merging
  - If existing pending tones are older than timeout (2 min), they're replaced instead of merged
  - Prevents unrelated incidents from merging together (e.g., tones 3+ minutes apart)
  - Logs: `existing pending tones for call X are too old (3.5 minutes), replacing with new tones`

### Alert System Improvements
- **Fixed tone set filtering** - Users now properly receive only selected tone sets
  - Added extensive debug logging throughout alert preference chain (frontend → API → backend)
  - Fixed API to always store empty array `[]` instead of `null` when no tone sets selected
  - Backend treats `null`, `""`, and `[]` as "alert for all tone sets"
  - Mobile app (Flutter) and web client (Angular) now properly send tone set selections
  - Debug logs show: `user X has selected specific tone sets: [id1, id2, ...]` or `user X wants ALL tone sets (none selected)`

- **Enhanced alert filtering logic**
  - Pre-alerts and tone alerts both respect user's tone set selections
  - Clear logging when user is skipped: `user X SKIPPED for 'Brookfield' (not in selected tone sets)`
  - Clear logging when user gets alert: `user X gets alert for 'Liberty Duty' (selected this tone set)`

### Performance & Reliability
- **Optimized transcription worker logic**
  - Transcription workers now check remaining audio duration after tone removal
  - Mark calls as transcription completed if mostly tones (prevents pending tones from waiting forever)
  - Better handling of tone-heavy audio files
  - Reduced unnecessary transcription queue entries

- **Improved logging**
  - Added detailed logs for tone detection: `tone detection: analyzed X samples at 16000 Hz, found X potential tone detections`
  - Added logs for remaining audio calculation: `call X has sufficient remaining audio after tone removal (8.0s of 11.0s total, 3.0s tones)`
  - Added logs for pending tone lifecycle: stored, merged, locked, replaced, attached
  - Added debug emoji indicators: 🔔 for tone set matching, 💾 for preference saves

### Bug Fixes
- Fixed compilation errors in tone detection and alert engine
- Fixed pending tone timeout not being respected during merge operations
- Fixed transcription status updates for tone-only calls
- Fixed race condition in pending tone management during concurrent transcriptions

---

## Version 7.0 Beta 2 - December 28, 2024

### Build System Fixes
- **Fixed missing Angular component files**: Added `config-sync` component files that were accidentally excluded from Git repository
  - Fixed `.gitignore` rule that was too broad (`config-sync/` → `/config-sync/`)
  - Users building from source no longer get "Module not found: Error: Can't resolve './tools/config-sync/config-sync.component'" error
  - Added `config-sync.component.ts`, `config-sync.component.html`, and `config-sync.component.scss` to repository

### Email & Configuration
- **Re-added SMTP email support** alongside existing Mailgun and SendGrid providers
  - Full TLS/SSL encryption support
  - Admin UI configuration for SMTP host, port, username, password
  - Option to skip certificate verification for self-signed certificates
  - Fixed SMTP configuration not saving properly in admin panel

### Radio Reference Import
- Fixed duplicate key errors during talkgroup imports
- Fixed groups and tags not being created/saved during imports
- Added support for updating existing talkgroups while preserving custom settings (tones, alerts, delays)
- Implemented upsert logic for sites (update existing or create new based on Radio Reference ID)
- Added automatic config reload after import to sync database-assigned IDs
- Added support for selecting multiple talkgroup categories simultaneously
- Sorted talkgroup categories alphabetically for easier navigation
- Added visual separators between dropdown options for improved readability
- Improved import success messaging with created/updated counts

### SDRTrunk Compatibility
- Fixed SDRTrunk 0.6.0 test connection compatibility issue
- Removed noisy test connection logs (now handled silently)
- Added detailed diagnostic logging for incomplete call data uploads
- Fixed talkgroup parsing to allow `talkgroup=0` for test connections

### Database & Performance
- **Removed MySQL/MariaDB support** - PostgreSQL is now the only supported database
  - Deleted `mysql.go` and all MySQL/MariaDB-specific code
  - PostgreSQL provides better concurrency, performance, and reliability for real-time operations
  - See migration guide in documentation for upgrading from MySQL/MariaDB
- **Dramatically improved call search performance** - Added composite index for 420x speed improvement
  - Added composite index `callUnits_callId_idx` on `callUnits` table for `(callId, offset)`
  - Reduced search query execution time from 23+ seconds to ~55ms (420x faster)
  - Fixed N+1 query problem in call search where correlated subquery was performing 201 sequential scans
  - Especially beneficial for mobile app call history searches
- Added automatic PostgreSQL sequence reset to prevent duplicate key errors
- Fixed sequence detection for case-sensitive table names (userGroups, registrationCodes)
- Sequences now automatically reset to MAX(id) + 1 on server startup
- Prevents duplicate key violations when creating new API keys, talkgroups, groups, tags, etc.

---

## Latest Updates

### December 28, 2024

**Email & Configuration:**
- Re-added SMTP email support alongside existing Mailgun and SendGrid providers
- Fixed SMTP configuration not saving properly in admin panel

**Radio Reference Import:**
- Fixed duplicate key errors during talkgroup imports
- Fixed groups and tags not being created/saved during imports
- Added support for updating existing talkgroups while preserving custom settings (tones, alerts, delays)
- Implemented upsert logic for sites (update existing or create new based on Radio Reference ID)
- Added automatic config reload after import to sync database-assigned IDs
- Added support for selecting multiple talkgroup categories simultaneously
- Sorted talkgroup categories alphabetically for easier navigation
- Added visual separators between dropdown options for improved readability
- Improved import success messaging with created/updated counts

**SDRTrunk Compatibility:**
- Fixed SDRTrunk 0.6.0 test connection compatibility issue
- Removed noisy test connection logs (now handled silently)
- Added detailed diagnostic logging for incomplete call data uploads
- Fixed talkgroup parsing to allow `talkgroup=0` for test connections

**Database & Performance:**
- **Removed MySQL/MariaDB support** - PostgreSQL is now the only supported database
- **Dramatically improved call search performance** - 420x faster with new composite index
  - Reduced search query execution time from 23+ seconds to ~55ms
  - Added composite index on `callUnits` table for `(callId, offset)`
  - Fixed N+1 query problem causing 201 sequential scans
- Added automatic PostgreSQL sequence reset to prevent duplicate key errors
- Fixed sequence detection for case-sensitive table names (userGroups, registrationCodes)
- Sequences now automatically reset to MAX(id) + 1 on server startup
- Prevents duplicate key violations when creating new API keys, talkgroups, groups, tags, etc.

## Version 7.0

**Make sure to backup your config and your database before updating to Version 7.0.**

### Core Version 7.0 Features (Original Rdio Scanner Project)

- New database schema now compatible with PostgreSQL. 

**SQLite Support Removed:**
SQLite support has been removed in v7 due to fundamental architectural limitations that make it unsuitable for Rdio Scanner's production workloads, even in v6. SQLite suffers from:
- **Database locking issues**: SQLite uses file-level locking which causes frequent "database is locked" errors when multiple processes or concurrent operations attempt to access the database simultaneously. This is particularly problematic with Rdio Scanner's high-concurrency architecture where multiple clients, call ingestion, transcription processing, alert engines, and admin operations all need simultaneous database access.
- **SQL_BUSY errors**: Under load, SQLite frequently returns SQL_BUSY errors when write operations conflict with reads, causing call ingestion failures, search timeouts, and client connection issues. This was a persistent problem even in v6 with the simpler architecture.
- **Performance limitations**: SQLite is designed for single-user or low-concurrency applications. Rdio Scanner's real-time nature requires high-throughput database operations (hundreds of calls per minute, simultaneous client queries, alert processing, transcription storage) which SQLite cannot handle efficiently. The lack of proper connection pooling and concurrent write support creates severe bottlenecks.
- **No true concurrent writes**: SQLite only allows one writer at a time, which creates contention when multiple systems are ingesting calls, storing transcriptions, updating user preferences, and processing alerts simultaneously.
- **File-based architecture**: The file-based nature of SQLite makes it unsuitable for distributed or high-availability deployments, and creates I/O bottlenecks that proper database servers avoid through optimized memory management and connection pooling.

For production deployments, PostgreSQL is required and provides proper concurrent access, connection pooling, and performance characteristics needed for Rdio Scanner's real-time, multi-user architecture.
- New Delayed feature which allows to delay ingested audio broadcasting for a specified amount of minutes.
- New alert sounds that can be assigned to groups, tags, systems and talkgroups.
- New system and talkgroup types to help identify the radio system.
- Talkgroups can now be assigned to more than one group.
- LED colors can now be assigned to groups, tags, systems and talkgroups.
- Better call duplicates detection, thanks to the new database schema.
- Tags toggle removed in favor of multi groups assignment for talkgroups.
- AFS systems option remove and replace by system/talkgroup type provoice.
- Newer API while retaining backward compatility.
- Integrated web app migrated to Angular 15.
- Simplified talkgroup importation to a specific system.
- New /reset url path that allow reseting the user access code and talkgroups selection.
- New #UNITLBL metatag for dirwatch.

---

## THINLINE DYNAMIC SOLUTIONS ENHANCEMENTS & ADDITIONS

The following features and fixes were added by Thinline Dynamic Solutions to the base Rdio Scanner v7.0:

### Latest Updates (December 28, 2024)

**New Features:**
- **SMTP Email Support Re-added**: Direct SMTP email provider support restored alongside SendGrid and Mailgun with full TLS/SSL encryption support and admin UI configuration
- **Interactive Setup Wizard**: Added comprehensive interactive setup wizard for first-time installation
  - Automatically detects if PostgreSQL is installed locally
  - Guides users through PostgreSQL installation with platform-specific instructions
  - Supports both local PostgreSQL setup (auto-creates database and user) and remote PostgreSQL server configuration
  - Generates configuration file automatically based on user inputs
  - Beautiful ASCII art radio scanner display with Ohio MARCS-IP branding
  - Handles incomplete or missing configuration files gracefully
  
- **Database Performance Optimization**: Dramatically improved mobile app search performance
  - Added composite index `callUnits_callId_idx` on `callUnits` table for `(callId, offset)`
  - Reduced search query execution time from 23+ seconds to ~55ms (420x faster)
  - Fixed N+1 query problem in call search where correlated subquery was performing 201 sequential scans
  - Migration system ensures index is applied to both new installations and existing databases

**Documentation Updates:**
- Updated all platform build scripts (Linux, Windows, macOS) to include Interactive Setup Wizard documentation
- Enhanced README.md with clear setup options (Interactive Wizard vs Manual)
- Updated `docs/setup-and-administration.md` with comprehensive wizard documentation
- All distribution packages now include updated setup instructions with both local and remote PostgreSQL options

**Bug Fixes:**
- Fixed invalid user account creation and last login dates showing "invalid date" or "1/1/2000"
  - Added migration to fix existing users with empty or invalid timestamps
  - CreatedAt and LastLogin fields now properly initialized with Unix timestamps
  - API returns `null` instead of `0` for never-logged-in users
  - Fixed NewUser() constructor to set proper default timestamps
- Fixed SDR Trunk auto-import issue where talkgroup name field was incorrectly set to talkgroup ID instead of label
  - Talkgroup name now properly uses label as fallback when name field is not provided
- Fixed Trunk Recorder radio ID -1 (unknown radio) causing database errors
  - Added validation to skip invalid unitRef values that exceed PostgreSQL bigint limits
  - -1 values from Trunk Recorder no longer cause "bigint out of range" errors
- Removed Cloudflare Turnstile CAPTCHA requirement from relay server registration (API key request)
  - Removed Turnstile widget and validation from frontend API key request dialog
  - Removed backend CAPTCHA verification check (controlled by turnstile_secret_key config)
  - Simplified registration flow for relay server connections

### Major Feature Additions

**User Account & Authentication System**
- Complete user registration and authentication system (email/password)
- Email verification system with branded HTML email templates
- PIN-based quick authentication for easy mobile access
- Password reset and account recovery system
- User profiles with first name, last name, ZIP code
- User-specific system access and talkgroup permissions
- Per-user delay settings (global, per-system, per-talkgroup)
- Account expiration dates for time-limited access

**User Groups & Multi-Tenant System**
- User Groups with hierarchical permission levels
- Group administrators who can manage their group's users
- Group-based system access control with granular permissions
- Group-based delay settings that cascade to users
- Max users per group limits for capacity management
- Public registration option per group
- Group-to-group user transfer system with approval workflow
- Registration codes with expiration dates and usage limits
- Email invitation system for adding users
- One-time or multi-use registration codes

**Stripe Integration & Billing System**
- Full Stripe payment processing integration
- Multiple pricing tiers (up to 3 pricing options per group)
- Subscription management (active/failed/expired status tracking)
- Two billing modes: per-user billing or group-admin billing
- Automatic subscription status tracking
- Payment failure handling and notifications
- Stripe customer and subscription ID management
- Integration with user account expiration

**Audio Transcription System**
- Multiple transcription provider support:
  - Google Speech-to-Text
  - Azure Speech-to-Text  
  - Whisper API (OpenAI compatible)
  - AssemblyAI
- Transcription queue processing system
- Confidence score tracking
- Multi-language detection and support
- Timestamped transcript segments
- Transcript storage in database
- Transcription status tracking (pending/processing/completed/failed)

**Alert & Notification Engine**
- **Tone Detection System:**
  - FFT-based frequency analysis for precise tone detection
  - Configurable tone sets per talkgroup
  - Two-tone sequential detection (A-tone + B-tone)
  - Long-tone detection support
  - Complex multi-tone pattern matching
  - Frequency tolerance configuration
  - Duration-based tone validation
  - Tone set library management
- **Keyword Matching System:**
  - Whole-word keyword matching in transcripts
  - Case-insensitive matching
  - Context extraction around matches
  - Multiple keyword lists per user
  - Shared keyword lists across users
  - Keyword match history and tracking
- **Push Notification System:**
  - OneSignal integration for mobile push
  - iOS and Android platform support
  - Custom notification sounds per device
  - Alert filtering based on user delay settings
  - Notification deduplication
  - Device token management
- **Per-User Alert Preferences:**
  - Enable/disable alerts per system/talkgroup
  - Select specific tone sets to monitor
  - Custom keyword lists per user per talkgroup
  - Email notification preferences
  - Alert history tracking

**Enhanced Site Management**
- Complete site database table with foreign key relationships
- Site ordering and organization
- Site resolution during call ingestion from both siteId and siteRef
- Site display on main screen with label and reference ID
- Site-based call filtering and search

**Email System**
- SMTP integration (Gmail, Office 365, custom SMTP servers)
- TLS and StartTLS security support
- Branded HTML email templates with custom logo
- Email verification messages
- Password reset emails with secure tokens
- User invitation emails
- Alert notification emails
- Transfer request approval emails
- Customizable email branding per instance

**Mobile Device Management**
- Device token registration for mobile apps
- Platform detection and management (Android/iOS)
- Custom notification sounds per device
- Multi-device support per user
- Device removal and cleanup

**Enhanced Access Control**
- Migration from simple "access codes" to full user account system
- Connection limits per user and per group
- Account expiration enforcement
- System/talkgroup granular permission controls
- Group-based permission inheritance
- Dynamic permission updates without server restart

**New Database Architecture**
New tables added in v7:
- `users` - Full user account system
- `userGroups` - User group management
- `userAlertPreferences` - Per-user alert configuration
- `keywordLists` - Shared keyword list management
- `alerts` - Alert history and tracking
- `transcriptions` - Audio transcription storage
- `keywordMatches` - Keyword match tracking
- `registrationCodes` - Registration code system
- `userInvitations` - Email invitation workflow
- `transferRequests` - Inter-group transfer system
- `deviceTokens` - Mobile device management
- `talkgroupGroups` - Multi-group talkgroup assignments
- `sites` - Enhanced site management

**Removed Features**
- Simple "Access Codes" system replaced by full user authentication
- Direct access code configuration replaced by user/group management

### Core Enhancements & Fixes

**Critical Bug Fixes**
- Fixed SQL GROUP BY clause error in call retrieval that prevented playing calls from search results
- Fixed stack overflow error in Delayer component caused by infinite recursion when restoring delayed calls
- Fixed critical infinite recursion in Delayer component by eliminating circular calls to EmitCall from within Delay methods
- Fixed security issue where delayed calls could be bypassed through direct call access (search calls, direct ID access, etc.)
- Fixed persistence issue where Default System Delay option was not being saved/loaded properly across server restarts
- Fixed search bypass issue - Search results now properly exclude calls that should be delayed based on current time and system delay settings
- Fixed SQL syntax errors - Resolved PostgreSQL compatibility issues with ORDER BY clauses and parameter placeholders
- Fixed database compatibility - SQL query construction now works correctly with PostgreSQL

**Default System Delay Enhancement**
- Added new "Default System Delay" configuration option that applies to all systems and talkgroups unless they have specific delay values set
- Stream delay in minutes that delays live audio streaming to clients (not recording delay)
- Global fallback with individual system/talkgroup override capability

**Delayed Call Security & Access Control**
- Delayed calls are now properly blocked from playback until their delay period expires
- Enhanced client error handling to display user-friendly error messages when delayed calls are accessed
- New "ERR" websocket message type for error notifications
- Comprehensive error display system using Material Design snackbars for immediate user feedback

**User-Specific Delay System**
- Comprehensive user access delay support throughout the entire call processing pipeline
- Enhanced delay logic - User access codes now properly respect individual delay settings (talkgroup, system, and global delays)
- Live call processing - Modified `EmitCall` function to use user delays instead of system defaults for all incoming calls
- Search functionality - Updated call search system to respect user-specific delays, ensuring consistent behavior between live and archived calls
- Delayer system - Fixed delayer component to properly handle user delays when processing calls
- Admin interface - New `/api/admin/user-edit` endpoint for updating existing access codes without requiring server restarts
- Real-time updates - Access code changes take effect immediately without server restarts
- Priority system - Implemented proper delay priority: talkgroup-specific → system-specific → user global → system default
- Enhanced UI indicators - Visual distinction between system-delayed calls, historical audio, and live audio with color-coded flags and tooltips

**Client-Side Persistence**
- Hold TG SYS persistent in local storage - Hold system and talkgroup preferences now persist across page refreshes and browser sessions
- User preferences saved to browser local storage for consistent experience

**Enhanced Site ID Support**
- Implemented comprehensive site resolution system supporting both database siteId and user-defined siteRef during call ingestion, API uploads, and main screen display
- Server-side: Enhanced call ingestion to resolve site information from both siteId and siteRef metadata
- API: Added site resolution logic to API call upload handler for proper site identification
- Client: Added site information display row on main screen showing site label and reference ID
- Parsers: Added support for siteId and siteRef metadata tags in multipart content parsing
- Database: Leverages existing site table structure with siteId (auto-increment) and siteRef (user-defined) fields

**Additional Enhancements**
- Added safety checks to prevent circular references and nil pointer dereferences in delay processing
- API Support for Radio Reference DB Direct Import

**Completed Features**
- ✅ Hold TG SYS persistent in local storage
- ✅ Ingest Site ID and API Site ID - Comprehensive site resolution for both database siteId and user-defined siteRef
- ✅ Display site # or label on main screen - Site information display with label and reference ID

**Known Outstanding Items**
- TODO: Ingest call DBFS and API call DBFS
- TODO: Search by UID

---

**END OF THINLINE DYNAMIC SOLUTIONS ENHANCEMENTS**

## Version 6.6

- From now on precompiled versions of macOS will be named as such instead of darwin.
- Better example for rtlsdr-airband that leverage the new #TGHZ, #TGKHZ and #TGMHZ meta tags for dirwatch.
- Fixed dirwatch definition not always showing mask field when type is default.
- Fixed truncated source ids with SDRTrunk parser (issue #265).
- Fixed admin logs not updating if no results are found.
- New parameter http://host:port/?id=xyz added to URL that allows multiple client instances with different talkgroup selections to be retained accross sessions.

_v6.6.1_

- Fixed search issue (issue #267).

_v6.6.2_

- Fixed authentication endless loop if wrong access code is entered.

_v6.6.3_

- Fixed dirwatch validation for type trunk-recorder (issue #280).

## Version 6.5

- Fixed API looping on malformed or invalid multipart content (issue #181, #212).
- Source code updated to GO 1.18 with `interface{}` replaced by `any`.
- Removed ingest mutex for performance reasons.
- Replaced all `path.Base()` by `filepath.Base()` to fix an issue with audio filenames on Windows.
- New `Branding Label` and `Email Support` options to show on main screen (issue #220).
- New temporary avoid feature (discussion #218).
- Fixed remote address regexp (issue #225).
- Added the `ident` to `new listener` log message (discussion #226).
- New populated talkgroups won't be activated on the client if its group (or tag) is turned off (issue #227).
- Removed the duplicated webapp section from the PDF document.

_v6.5.1_

- Fixed broken functionality for `HOLD SYS` and `HOLD TG` (issue #228).

_v6.5.2_

- Fixed erratic listeners count.
- Show call date on main screen when call is older than one day (issue #229).
- Fixed dirwatch #DATE, #TIME and #ZTIME regexp to accomodate filenames like 20220711082833 (issue #235).

_v6.5.3_

- Return of the -admin_password option to reset the administrator password in case of forgetting.
- New `<iframe>` wrapper in `docs/examples/iframe` for those who want to give more information to their users.
- Fixed systems.write constraint failed (issue #241).
- Add filename to dirwatch error messages (issue #248).
- Dirwatch.type=default now defaults to the current date and time if none are provided by the metatags (discussion #250).

_v6.5.4_

- Fixed some warnings when linting server code.
- New dirwatch type `DSDPlus Fast Lane` (discussion #244).
- Added new error catches on dirwatch (issue 254).
- Fixed search by inaccurate time (issue #258).
- Reverted sync.Map to regular map with sync.Mutex.

_v6.5.5_

- Fixed concurrent map read and map write on dirwatch.

_v6.5.6_

- Fixed Clients lockup by removing mutex on some unecessary Clients methods.
- Better `DSDPlus Fast Lane` parser. Tested with `ConP(BS)`, `DMR(BS)`, `NEXEDGE48(CS)`, `NEXEDGE48(CB)`, `NEXEDGE48(TB)`, `NEXEDGE96(CB)`, `NEXEDGE96(CS)`, `NEXEDGE96(TB)`, `P25(BS)` and `P25`.
- Fixed unit aliases not displaying on the main screen under certain circumstances.
- New incremental debouncer for emitting listeners count.

## Version 6.4

- New `-cmd` command line options to allow advanced administrative tasks.
- New playback mode goes live options which is not enabled by default (issue #175).
- Fixed logs retrieval from administrative dashboard (issue #193).
- Improved field conversions when retrieving calls from a mysql/mariadb database (issue #194, #198).
- Highlight replayed call on the history list (issue #196).

_v6.4.1_

- New 12-Hour time format option (issue #205).
- New audio conversion options which replace the disable audio conversion option.
- Keep database connections open and don't close them when idle.
- Log the origin of listeners.
- Fixed timestamp format when checking for call duplicates.
- Fixed http timeouts on call ingestions or admin config save when dowstream takes too long (issue #197).

_v6.4.2_

- Revert the last changes to the SDR Trunk parser (issue #206).

_v6.4.3_

- Add a note on the dirwatch admin screen about sdr-trunk.
- Starts client read/write pumps before registering with the controller (issue #181, #212).

_v6.4.4_

- Don't emit calls to listeners in separate GO routine to stay in sync with call ingestion.

_v6.4.5_

- SQL idle connections now expiring after 1 minute.
- Reverted defer rows.Close() to simple rows.Close().

## Version 6.3

- Changed scroll speed when drag droping talkgroups or units in a system (discussion #170).
- System Ids listed in the `Config / Options / AFS Systems` will have their talkgroup Ids displayed in AFS format (issue #163).
- New dirwatch meta tags #GROUP #SYSLBL #TAG #TGAFS and #UNIT for better ProScan compatibility (issue #164).
- Playback mode will now catch up to live (issue #175).
- Dirwatch code rewrite (issue #177).

_v6.3.1_

- Playback mode catch up to live, then swith to livefeed mode.
- Removed the mutex lock on Clients.Count which led to a deadlock and froze call ingestion.

_v6.3.2_

- New #TGLBL metatag for dirwatch for ProScan (%C) or alike.
- Fixed `semacquire` lockup in Clients (issue #177, #181, #182).
- Replay button now replays from history if pressed multiple times quickly (issue #186).

_v6.3.3_

- Fixed concurrent map writes fatal error in dirwatch (issue #187).
- Brighter LED colors and new orange color.
- Fixed call id when retrieved from a MySQL database.
- Add loudnorm audio filter to the ffmpeg audio conversion.
- Show the real IP address in the logs taking into account if behind a proxy.
- Fixed panic when emitting a call to clients.

_v6.3.4_

- Fixed ffmpeg audio filter not available on older version (issue #189).
- Improved logging when run as a service, Windows users can now see these logs in the events viewer.
- Dirwatch now catches panic errors and logs them.

_v6.3.5_

- Replace standard map with sync.map in dirwatch.
- Fixed the ffmpeg version test.
- Fixed led color type, orage -> orange.
- Fixed incorrect options when reading from a mysql database (issue #190).

_v6.3.6_

- Fixed systems order properties not sent to clients.
- Fixed side panels not scrolling to top when opened.

## Version 6.2

- New max clients options which is 200 by default.
- New show listeners count options which is disabled by default (issue #125).
- Fixed panic: concurrent write to websocket connection on goroutine.
- Fixed units import from SDR Trunk (issue #150).

_v6.2.1_

- Fixed SIGSEGV error in Units.Merge (issue #151).

_v6.2.2_

- Fixed another SIGSEGV error in Units.Merge (issue #151).

_v6.2.3_

- New random UUID in the JSON-Web Token payload.
- Fixed dirwatch not properly shutting down when a new configuration is applied.
- Fixed dashboard logout not sending HTTP 200 OK status.
- Clear the active dirwatch list when stopped.
- Pauses calls ingestion before database pruning.
- Fixed regex for units in driwatch type SDRTrunk (discussion #155).
- Update SQLite driver.

_v6.2.4_

- Fixed call frequencies table not being transmitted to downstream.
- Avoid using setInterval and setTimeout in the webapp.
- Fixed talkgroup search filter upon new configuration (issue #158).

_v6.2.5_

- Fixed unnecessary auto populate of unit id/label (issue #160).

## Version 6.1

- Calls now support patched talkgroups.
- New search patched talkgroups option which is disabled by default.
- Talkgroups and units are now stored in their own database table.
- New units CSV importer.
- Fixed blacklisted talkgroups being created anyway when autopopulate is enabled.
- Fixed compatibility with mysql/mariadb (default sqlite is still recommended).

_v6.1.1_

- Fixed `unknown datetime format sql.NullString` error.

_v6.1.2_

- Fixed image links in webapp.md (issue #76).
- Fixed SIGSEGV when trying to autopopulate (issue #77).
- Fixed parsing SDRTrunk meta data.
- Dirwatch type trunk-recorder now deletes json files without audio (when deleteAfter is set).
- Add a new `docs/update-from-v5.md` document.

_v6.1.3_

- Fixed concurrent config write when autopopulate is enabled (issue #77).
- Fixed API in regards to audio filename and audio type (issue #78).
- Fixed migration error on mysql database (issue #86).
- Fixed some calls not playing on the native app (issue #87).
- Fixed admin password not read from mysql.

_v6.1.4_

- Talkgroup label now syncs with the talkgroup_tag from the API or dirwatch (issue #80).
- Fixed more migration errors on mysql database (issue #86).
- Fixed config export not working with non latin-1 characters (issue #89).
- Fixed talkgroup label from dirwatch type sdrtrunk (discussion #98).
- Fixed SIGSEGV (issue #100).
- New `patch` indicator for patched talkgroups.

_v6.1.5_

- Fixed trunk-recorder API (issue #104).
- Fixed for avoid/patch flags on main display not beaving as expected.
- Fixed downstream not sending sources data.
- Fixed dirwatch crashing when config is updated.

_v6.1.6_

- Fixed webapp not reporting the correct version.

_v6.1.7_

- More concurrency mutexes to resolve SQL_BUSY errors.
- Better internal management of dirwatches.
- Fixed SDRTrunk files not being ingested (discussion #108).
- Fixed Trunk Recorder talkgroup_tag assign to the wrong property (issue #115).
- Improved the way the talkgroup label and name are autopopulated. If Trunk Recorder sends a talkgroup_tag with an empty value or with a single `-`, it will not overwrite the talkgroup label.

_v6.1.8_

- New dirwatch masks #TGHZ, #TGKHZ and #TGMHZ which allow to set talkgroup id based on frequency.

_v6.1.9_

- Fixed talkgroup sorting issue when importing from a CSV file (issue #119).
- Fixed SIGSEGV (issue #120).

_v6.1.10_

- Backport dirwatch delay value from v5.1.

_v6.1.11_

- Fixed connection errors when behind a reverse-proxy.
- Fixed disappearing talkgroups (issue #127).

_v6.1.12_

- Fixed too many open files (issue #129).
- Cosmetic: AVOID and PATCH flags now only appear when needed.

_v6.1.13_

- Better handling of dead client connections.
- Fixed too many open files (issue #129).
- Remove net.http error messages from the output (issue #131).

_v6.1.14_

- Fixed FAQ section not being added to the PDF documents.
- Bump delay before killing unauthenticated clients from 10 seconds to 60 seconds.
- Remove the gitter.im support forum from the documentation and prefer github discussions.

_v6.1.15_

- Fixed access and downstreams order not retained.
- Remove the self-signed certificate generator (-ssl create) as it was causing more problems than solutions.
- Client handling and call ingestion now run on 2 different threads (issue #135).
- Fixed downstream talkgroup select keeps reverting to all talkgroups (issue #136).

_v6.1.16_

- Fixed concurrent map access for clients.
- Some tweaks to websocket management.

## Version 6.0

- Backend server rewritten in Go for better performance and ease of installation.
- New toggle by tags option to toggle talkgroups by their tag in addition to their group.
- Buttons on the select panel now sound differently depending on their state.
- You can now filter calls by date and time on the search panel.
- Installable as a service from the command line.
- Let's Encrypt automatic generation of certificates from the command line.
- A bunch of minor fixes and improvements.

### BREAKING CHANGES SINCE V5

[Rdio Scanner](https://github.com/chuot/rdio-scanner) is now distributed as a precompiled executable in a zip file, which also contains documentation on how it works.

The backend server has been completely rewritten in GO language. Therefore, all the subpackages used in v5 had to be replaced with new ones. These new subpackages do not necessarily have the same functionality as those of v5.

- No more polling mode for _dirwatch_, which in a way is a good thing as polling was disastrous for CPU consumption. The alternative is to install a local instance and use the downstream feature to feed your main instance.
- Due to the polling situation, the Docker version of Rdio Scanner doesn't have the dirwatch feature.
- Default database name changed from _database.sqlite_ to _rdio-scanner.db_. You will need to rename your database file with the new name if you want to convert it. Otherwise, a new database will be created.

_v6.0.1_

- Fixed button sound on select panel for TG (beep state inverted)
- Auto populate system units (issue #66)

_v6.0.2_

- Try to fix the SQL_BUSY error (issue #67).
- Fixed `-service stop` timing out before exiting.
- Drop the ApiKey uniqueness of the downstreams database table.
- Fixed auto-populating the database with empty units tag.

_v6.0.3_

- Fixed strconv.Atoi: invalid syntax for dirwatch type sdrtrunk.
- Fixed the new version available dialog opening more than once.

_v6.0.4_

- Fixed wrong time calculation in prune scheduler.
- More fix on the SQL_BUSY error (issue #67).
- Support files (certs, db, ini) are now created in the same folder as the executable, if the folder is writable, or under a `Rdio Scanner` folder in the user's home folder.
- Some code refactoring.

_v6.0.5_

- Force mime type to `application/javascript` for `.js` extensions. (see https://github.com/golang/go/issues/32350).
- New `-base_dir` option to specify the directory where all data will be written.
- New Docker container with disabled dirwatch.

_v6.0.6_

- Fixed an issue with not closing the database when restarting the host platform (issue #71).
- Fixed SDRTunk parser when artist tag contains CTCSS tones.
- Platforms linux/amd64, linux/arm and linux/arm64 are now available for the Docker container.

_v6.0.7_

- Fixed dropped connections when going through a proxy.

## Version 5.2

- Change to how the server reports version.
- Fixed cmd.js exiting on inexistant session token keystore.
- Fixed issue with iframe.
- Node modules updated for security fixes.

_v5.2.1_

- Fixed talkgroup header on the search panel (issue #47).
- Update dirwatch meta tags #DATE, #TIME and #ZTIME for SDRSharp compatibility (issue #48).
- Fixed dirwath date and time parsing bug.
- Configurable call duplicate detection time frame.

_v5.2.2_

- Little changes to the main screen history layout, more room for the second and third columns.
- Node modules updates.

_v5.2.3_

- Change history columns padding from 1px to 6px on the main screen.
- Fixed a bug in the admin api where the server crash when saving new config from the admin dashboard.

_v5.2.4_

- Updated to Angular 12.2.
- New update prompt for clients when server is updated.
- Fixed unaligned back arrow on the search panel.

_v5.2.5_

- STS command removed from the server.
- Minor fixes here and there.
- README.md updated.
- Documentation images resized.

_v5.2.6_

- Fixed crash when when options.pruneDays = 0.

_v5.2.7_

- Fixed handling of JSON datatypes on MySQL/MariaDB database backend.
- Fixed listeners count.

_V5.2.8_

- Fixed SQLite does not support TEXT with options.

_V5.2.9_

- Fixed bad code for server options parsing.
- Increase dirwatch polling interval from 1000ms to 2500ms.

## Version 5.1

This one is a big one... **Be sure to backup your config.json and your database.sqlite before updating.**

- With the exception of some parameters like the SSL certificates, all configurations have been moved to an administrative dashboard for easier configuration. No more config.json editing!
- Access codes can now be set with a limit of simultaneous connections. It is also possible to configure an expiration date for each access codes.
- Auto populate option can now be set per system in addition to globally.
- Duplicate call detection is now optional and can be disabled from the options section of the administrative dashboard.
- On a per system basis, it is now possible to blacklist certain talkgroup IDs against ingestion.
- Groups and tags are now defined in their own section, then linked to talkgroup definitions.
- Server logs are now stored in the database and accessed through the administrative dashboard, in addition to the standard output.
- Talkgroups CSV files can now be loaded in from the administrative dashboard.
- Server configuration can be exported/imported to/from a JSON file.
- The downstream id_as property is gone due to its complexity of implementation with the new systems/talkgroups selection dialog for access codes, downstreams and apikeys.
- The keyboard shortcuts are a thing of the past. They caused conflicts with other features.
- Minor changes to the webapp look, less rounded.
- Talkgroup buttons label now wraps on 2 lines.

_v5.1.1_

- Fixed database migration script to version 5.1 to filter out duplicate property values on unique fields.
- Fixed payload too large error message when saving configuration from the administrative dashboard.
- Bring back the load-rrdb, load-tr and random uuid command line tools.

_v5.1.2_

- Fixed config class not returning proper id properties when new records are added.
- Fixed database migration script to version 5.1 when on mysql.
- Fixed bad logic in apiKey validation.
- Remove the autoJsonMap from the sequelize dialectOptions.
- Client updated to angular 12.

## Version 5.0

- Add rdioScanner.options.autoPopulate which by default is true. The configuration file will now be automatically populated from new received calls with unknown system/talkgroup.
- Add rdioScanner.options.sortTalkgroupswhich by default is false. Sort talkgroups based on their ID.
- Remove default rdioScanner.systems for new installation, since now we have autoPopulate.
- Node modules update.

_v5.0.1_

- Remove the EBU R128 loudness normalization as it's not working as intended.
- Fixed the API key validation when using the complex syntax.

_v5.0.2_

- Fixed rdioScanner.options.disableAudioConversion which was ignored when true.

_v5.0.3_

- Fixed error with docker builds where sequelize can't find the sqlite database.

_v5.0.4_

- Improvement to load-rrdb and load-rr functions.
- Sort groups on the selection panel.
- Allow downstream to other instances running with self-signed certificates.
- Node modules update.

_v5.0.5_

- Node modules security update.
- Improve documentation in regards to minimal Node.js LTS version.
- Add python to build requirements (to be able to build SQLite node module).

## Version 4.9

- Add basic duplicate call detection and rejection.
- Add keyboard shortcuts for the main buttons.
- Add an avoid indicator when the talkgroup is avoided.
- Add an no link indicator when websocket connection is down.
- Node modules update.

_v4.9.1_

- Add EBU R128 loudness normalization.
- dirWatch.type="trunk-recorder" now deletes the JSON file in case the audio file is missing.
- Fixed downstream sending wrong talkgroup id.

_v4.9.2_

- Add Config.options.disableKeyboardShortcuts to make everyone a happy camper.

## Version 4.8

- Add downstream.system.id_as property to allow export system with a different id.
- Add system.order for system list ordering on the client side.
- Fixed client main screen unscrollable overflow while in landscape.
- Fixed issue 26 - date in documentation for mask isn't clear.
- The skip button now also allows you to skip the one second delay between calls.
- Node modules update.

_v4.8.1_

- Refactor panels' back button and make them fixed at the viewport top.
- Node modules update.

_v4.8.2_

- Fixed dirWatch.type='sdr-trunk' metatag artist as source is now optional.
- Fixed dirWatch.type='sdr-trunk' metatag title as talkgroup.id.
- Web app now running with Angular 11.
- Node modules update.

_v4.8.3_

- Add the ability to overwrite the default dirWatch extension for type sdr-trunk and trunk-recorder.
- Fixed dirWatch.disabled being ignored.
- Node modules update.

_v4.8.4_

- Fixed the timezone issue when on mariadb.
- Fixed downstream sending wrong talkgroup id.
- Node modules security update.

_v4.8.5_

- Fixed broken dirwatch.delay.
- Node modules update.

## Version 4.7

- New dirWatch.type='sdr-trunk'.
- New search panel layout with new group and tag filters.
- Add load-tr to load Trunk Recorder talkgroups csv.
- Remove Config.options.allowDownloads, but the feature remains.
- Remove Config.options.useGroup, but the feature remains.
- Bug fixes.

_v4.7.1_

- Fixed crash on client when access to talkgroups is restricted with a password.

_v4.7.2_

- Fixed Keypad beeps not working on iOS.
- Fixed pause not going off due to the above bug.

_v4.7.3_

- Fixed websocket not connection on ssl.

_v4.7.4_

- Fixed display width too wide when long talkgroup name.

_v4.7.5_

- Fixed playback mode getting mixed up if clicking too fast on play.
- Fixed side panels background color inheritance.
- Node modules update.

_v4.7.6_

- Fixed search results not going back to page 1 when search filters are modified.
- Skip next button no longer emit a denied beeps sequence when pushed while there's no audio playing.
- Node modules update.

## Version 4.6

- Fixed documentation in regards to load-rrd in install-github.md.
- Fixed database absolute path in config.json.
- Remove config.options.useLed.
- Rename Config.options.keyBeep to Config.options.keypadBeeps.
- Config.options.keypadBeeps now with presets instead of full pattern declaration.
- Bug fixes.

## Version 4.5

- Config.options.keyBeep which by default is true.
- Bug fixes.

## Version 4.4

- Config.systems.talkgroups.patches to group many talkgroups (patches) into one talkgroup.id.
- Config.options now groups allowDownloads, disableAudioConversion, pruneDays, useDimmer, useGroup and useLed options instead of having them spread all over the config file.
- Client will always display talkgroup id on the right side instead of 0 when call is analog.
- Fixed annoying bug when next call queued to play is still played even though offline continuous play mode is turned off.
- Talkgroup ID is displayed no matter what and unit ID is displayed only if known.

## Version 4.3

- Add metatags to converted audio files.
- Automatic database migration on startup.
- Client now on Angular 10 in strict mode.
- Dockerized.
- Fixed downstream not being triggered when a new call imported.
- Fixed dirWatch mask parser and new mask metatags.
- Fixed stop button on the search panel when in offline play mode.
- Fixed SSL certificate handling.
- Rewritten documentation.

## Version 4.2

- Fixed possible race conditions....
- Added websocket keepalive which helps mobile clients when switching from/to wifi/wan.
- Better playback offline mode animations and queue count.
- New dirWatch.mask option to simplify meta data import.

## Version 4.1

- New playback mode.

## Version 4.0

- GraphQL replaced by a pure websocket command and control system.
- `server/.env` replaced by a `server/config.json`.
- Systems are now configured through `server/config.json`, which also invalidate the script `upload-system`.
- Indexes which result in much faster access to archived audio files.
- Add SSL mode.
- Restrict systems/talkgroups access with passwords.
- Directory watch and automatic audio files ingestion.
- Automatic m4a/aac file conversion for better compatibility/performance.
- Selectively share systems/talkgroups to other instances via downstreams.
- Customizable LED colors by systems/talkgroups.
- Dimmable display based on active call.

### Upgrading from version 3

- Your `server/.env` file will be used to create the new `server/config.json` file. Then the `server/.env` will be deleted.
- The `rdioScannerSystems` table will be used to create the _rdioScanner.systems_ within `server/config.json`. Then the `rdioScannerSystems` table will be purged.
- The `rdioScannerCalls` table will be rebuilt, which can be pretty long on some systems.
- It is no longer possible to upload neither your TALKGROUP.CSV nor you ALIAS.CSV files to _Rdio Scanner_. Instead, you have to define them in the `server/config.json` file.

> YOU SHOULD BACKUP YOUR `SERVER/.ENV` FILE AND YOUR DATABASE PRIOR TO UPGRADING, JUST IN CASE. WE'VE TESTED THE UPGRADE PROCESS MANY TIMES, BUT WE CAN'T KNOW FOR SURE IF IT'S GOING TO WORK WELL ON YOUR SIDE.

## Version 3.1

- Client now on Angular 9.
- Display listeners count on the server's end.

## Version 3.0

- Unit aliases support, display names instead of unit ID.
- Download calls from the search panel.
- New configuration options: _allowDownload_ and _useGroup_.

> Note that you can only update from version 2.0 and above. You have to do a fresh install if your actual version is prior to version 2.0.

## Version 2.5

- New group toggle on the select panel.

## Version 2.1

- Various speed improvements for searching stored calls.

## Version 2.0

- Ditched meteor in favour of GraphQL.

## Version 1.0

- First public version.
