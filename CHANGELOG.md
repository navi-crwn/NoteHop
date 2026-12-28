# Changelog

What changed in NoteHop, newest first, written for the people who use it.

## [Unreleased]

## [1.8.0] - 2026-12-29 - Safer sharing, readable diagrams, and quick long notes

### Added

- **Security: a notice when recovery codes may belong to an old username.** If your username changed after you made your codes and NoteHop cannot tell which name they belong to, the Security page says so and asks you to make new ones. The recovery page then has a field for the username you had when you made them.
- **My notes: import shows how far it is.** Importing an export file shows how many notes are done, takes files with more than 500 notes, and offers to show which ones could not be imported.
- **Fixed copies: a mark for copies that are not encrypted.** If you encrypted a note after making copies of it, the Share window shows which copies still open without the key.
- **Installing on your own server: rescue-inbox.** This command takes lost inbox keys from a backup, so messages open again. With -dry-run it only says what it would do. See the self-hosting guide.
- **Installing on your own server: notehop reports.** Lists what readers sent with "Report this note", for servers without a control center. Until now such reports could not be read there. With -done and its number a report is marked as handled, and notehop help lists all commands.
- **Installing on your own server: --no-backup.** update.sh has this option for people who keep their own copy of the database.

### Changed

- **Your public page: your username is the one from HOP ID.** Names with dots and dashes work here too now. If your HOP ID name cannot be used, NoteHop picks a neutral name. The address of your old page leads to the new one, and nobody else can take your old name for 90 days.
- **Your public page follows your HOP ID setting.** If you chose not to say who made what you share, your page is not shown.
- **My notes on a phone: titles have the full width.** The buttons stand below the title. A note you tick stays in sight above the selection bar, messages no longer cover the bar, and the bar is lower.
- **Limits on requests.** They now count per account as well as per connection, and a home connection with IPv6 counts as one. When something is refused, the page knows how long to wait, and large imports slow down instead of failing.
- **Attachments: visitors share half of the space.** People without an account can no longer fill all of it and keep everyone else from attaching files.
- **Home page: the GitHub numbers stay.** The last numbers are kept when GitHub cannot be reached or the site restarts, and there are no empty boxes when there are none.
- **Fixed copies follow the limits of the note.** A copy now has the same end date, view limit, opening time and networks as its note, and one count of views for both. Copies made by a signature before this update get the limits too. Copies you made yourself stay as they are.
- **Encrypting a basic note.** Fixed copies that open without a key have to be deleted first. Before, they stayed readable and nothing told you.
- **Duplicate keeps what protects the note.** The copy has the same password, content warning, view limit and lifetime.
- **"Open it if I'm away" and an end date.** When the note would be deleted before it opens, its owner now sees a warning.
- **Inbox: switched off means off.** When the people who run the site switch off the inbox of a note, its owner can no longer switch it on again.
- **Privacy page: more exact.** It says what the cookies are for, that your browser loads fonts and dialogs from hel.ink, that the server can read the names of folders and tags, and how long copies, reports and names stay after something is deleted. The FAQ now says the same.
- **Fixed copies: one name.** Some pages and messages called them snapshots.
- **Languages: one way of speaking to you.** Indonesian says "kamu" everywhere, Russian "вы", French "vous" and Chinese "你". They were mixed before. Indonesian also uses one word each for link, password and file.
- **Status page.** The line about the HOP watchdog is shown on hel.ink only, because it does not watch other servers.
- **Diagrams and text cleaning: newer libraries.** Mermaid 11.16.1 draws the diagrams and DOMPurify 3.5.0 keeps harmful code out of notes.

### Fixed

- **Editing together: text typed without a connection is no longer lost.** If your connection dropped while somebody else was writing in the same note, NoteHop replaced what you had typed meanwhile with their text once you were back. Now both are put together, and where two people wrote at the same spot both texts stay. The same goes for a version saved from another app or from a tab without the live connection.
- **Editing together: "Saved together" is now only shown when it is true.** With the same note open in another tab that only showed it, your changes could stay unsaved while the page said they were saved, and were lost when you closed it. Only a tab with the editor open saves for the others now. The others say "Not saved" until it is done and save by themselves after a few seconds if needed.
- **Editing: a save that failed is tried again by itself.** Before, nothing happened until you typed the next letter. On a phone the note is also saved when you switch to another app.
- **Inbox: messages stay readable when you switch it off.** Switching the inbox off, or off and on again, made every message it had received unreadable for good. The key now stays with the note. If you were hit by this, open the note with your owner link on a device where you had opened it before: when that device still has the key, the messages come back everywhere. Otherwise ask the people who run the site to look in their backups.
- **Signatures no longer get around the limits of a note.** Signing kept a copy that never ended, also for a note with an end date, a view limit or a list of networks. The version history was open to people who could not open the note itself.
- **Reports: a removed note takes its fixed copies with it.** They stayed online before.
- **Deleted accounts.** Copies of notes made before you signed in are deleted too.
- **My notes: more than 500 notes.** The list stopped at 500. It now shows all of them, and moving, tagging, exporting and deleting work on any number.
- **My notes: exports have the ticks and the replies.** Importing puts the replies below the text, with name and date. A web page from the file stays a web page.
- **Type of a note.** Changing it keeps the ticks.
- **Messages are above an open window.** A message that appeared while the Share window was open was behind it and hard to read.
- **notehop get, ssh and /raw print ticks and replies.** The notehop command can open a note with a content warning when you add -accept-warning.
- **Inbox: "Stop changes" counts for messages too.** They were still added after that date.
- **My notes: Edit opens the editor.** Since 1.7.0 it opened the note for reading, and you had to press Edit again. You also stay in the editor now after changing the link name or the type of a note.
- **A new link name keeps the note on this device.** After you changed the name of a basic note's link, the list of notes on this device still had the old one, and NoteHop removed it there together with your owner link.
- **Nearby devices: no endless "connecting…".** When a device cannot be reached directly, for example because a VPN is on, the page says so after 20 seconds.
- **Checklists: ticks from others stay.** Ticks that people set while the owner was writing were lost at the next save.
- **Recovery codes work after a new username.** Changing your HOP ID username, or linking a HOP ID, could make all your recovery codes useless without a word. New codes no longer depend on the name, and codes you already have work again wherever the old name is known.
- **Your public page never shows your e-mail address in its name.** For some accounts the username was made from the part before the @. Those get their HOP ID name at the next sign-in, or a neutral one.
- **Notes stay open after a new username.** A browser that had your vault open no longer asks for the vault key again when your username changes.
- **Suspended accounts: their public page and basic notes are not shown.** They come back when the account is active again. Encrypted notes still open for people who have their link. A suspension that was lifted while NoteHop was offline now ends at your next sign-in.
- **Deleted accounts: files that were never part of a note are deleted too.** They stayed until they expired. The username of a deleted account is reserved for 90 days.
- **New note on a phone.** In Russian the page was wider than the screen, because a settings button did not fit. Long button texts now take two lines.
- **Features page: the cards fit.** On a computer the row of cards was wider than the page and ran to the right edge of the window. It is centred now.
- **Import with a locked vault.** NoteHop now asks you to unlock the vault first. Before, encrypted notes from the file could not be opened afterwards.
- **Counts in every language.** "1 note", "2 notes" and their forms in the other languages replace "note(s)".
- **Signing out.** A picture or a link on another site can no longer sign you out.
- **Lock and Sign out: the browser forgets your account's notes.** Titles and full links of notes you made on a computer stayed there, so the next person could open and change them. They are removed now. Notes made without an account stay. If a key is only in this browser, it is saved in your vault first, or you are asked.
- **Sign out: Back and other tabs show nothing of your account.** A note you had open came back with the Back button, and other tabs kept showing your list. They close now, after saving what you were writing. This also works when you sign out in another HOP app.
- **Top bar: it fits every screen.** On small phones and tablets the bar was wider than the screen in most languages, and links took two lines. On the smallest phones "Sign in" is an icon now.
- **Writing without the preview: the text field uses the whole width.** It stopped at a little more than half of the editor.
- **"More" on a note: the keyboard stays where it was.** After closing History, Report, Delete or the question about a fixed copy, the focus is back on the button instead of at the top of the page.
- **Attachments: the place where a photo was taken is always removed.** Dropped and chosen photos kept it, and small pasted ones too. The picture itself stays as it was.
- **Offline copies of pages no longer keep the key of a note.** The browser stored the full address of each note page you opened, key included.
- **Burn after reading: a check of the /raw address does not open the note.** "curl -I" and the preview of a chat app used up a basic note that can be read once, before anybody saw the text.
- **Note settings: two changes at the same moment are both kept.** One of them could get lost, for example when the note was open in two tabs.
- **Names in Japanese, Russian and other scripts are not cut in the middle of a letter.** A long name from your HOP ID ended in a broken character.
- **Mock API: errors are sentences.** A note that opens later or allows other networks only answered with an internal name.
- **Installing on your own server: signing out only leads to your own domain.** With a hub on a domain like example.co.uk, a prepared link could send people to any other .co.uk site afterwards.
- **Second password: it no longer gives itself away.** The page with the fake text had no live bar, and kept trying to connect. What a link allows is now shown only after the real password, because the fake text always opens as view only.
- **FAQ: what the server knows about a second password.** It said that the server cannot tell the real text from the fake one. The server can read neither, but it does know that a note has a second password and how often it was used.
- **Every page: you can see where the keyboard is.** The line around a button, field or tab was too pale, and some boxes cut it off. It is a solid line now, in all three colour sets, light and dark.
- **Note page: the title field has the whole width while you edit.** It ended after about half the page. The field for a reply does too, and the bar with the buttons shows no loose line on a tablet.
- **Long notes open and save much faster.** A note of 700 KB with many headings and tasks took ten seconds to open and more to create. It opens in about two now, and pasting a long text no longer stops the page.
- **My notes: quick with thousands of notes.** With 5,000 notes the page stood still for almost a second at some letters in the search.
- **Commands with a slash.** The list no longer closes by itself while you type, for example when the text moves up for a new line. Enter then added a line instead of running the command.
- **Top bar and Security page.** The links fit at every window width and long buttons fit a phone, also when the site's own font has not loaded.
- **My notes on a tablet.** The details of a note are no longer cut off.
- **Every page: warnings and small labels are easier to read.** The word "Basic", red messages and the labels in the pictures on the home page were too pale on a light background.
- **Offline: pages also open when the connection says nothing.** On a hotel network that is connected but does not answer, the page stayed empty. After four seconds you now get the saved copy.
- **Sign out: saved pages of your account are not shown without a connection.** This also goes for a sign-out in another HOP app.
- **Installing on your own server: a folder with a space in its name.** The service did not start there, and the commands the scripts print for copying did not work.
- **Installing on your own server: the self-test asks the new program.** When an older NoteHop still ran on the port, the installer could say that the new one had started and answered.
- **Control center: it no longer gets the names of links that allow changes.** All links of a note share one key, so a moderator who also had the link for reading could have changed the note. The control center now gets the link for reading, and only the kind of the other links.
- **Control center: it knows when the owner of a note is suspended.** The page of such a note is not found, and until now the control center still linked to it.
- **My notes: notes you wrote before signing up are offered.** The question whether to add them to your account was only on the Vault page.
- **New note: nothing is lost when your sign-in has ended.** If you were signed out on another device while you wrote, the note is saved in the list on this device, and My notes offers to add it to your account.
- **Diagrams: readable in the dark look, and at their own size.** The words were light grey on a white card, and a diagram of two boxes was stretched over the whole page. Diagrams now stand in the middle, in dark ink on white, on paper too.
- **Diagrams: line breaks in a label work.** A diagram with a line break or a hard space in the text of a box was an empty space on the page. Diagrams the browser cannot show now say so and show their source.
- **Diagrams: one that cannot be drawn no longer blocks the others.** A Gantt chart that excluded every day of the week kept all diagrams after it on "Loading…" and could slow down other tabs.
- **Notes that are too large say so.** The message was "empty or damaged", also over the API and in the command line tool.
- **Command line: notehop new saves nothing it would change.** A file that is not UTF-8 text lost characters without a word, an empty text became an empty note, and options after the file name were ignored. Each of these is an error now. SSH refuses text that is not UTF-8 too.
- **Command line: takedown in the wrong folder says that there is no database.** It made an empty one and answered "no note".
- **SSH: a note that opens later says when.** The answer was an internal name.
- **Installing on your own server: the nginx example sends pages compressed.** The page for a new note is about 220 KB instead of 716.
- **Installing on your own server: no empty database when a disk is not connected.** When the .env names a database that is not there, install.sh and update.sh say so and ask first. With --yes they stop.
- **Installing on your own server: a changed setting reaches the right line.** With a comment above it that begins with the same name, install.sh wrote over the comment and the old value stayed in use.
- **Installing on your own server: a hub whose .env you may not read.** install.sh ended without a word. It says now which file it cannot read.
- **Installing on your own server: running install.sh again keeps everything.** It started to install a second hub, and it did not read some values in .env back the way it wrote them. Now the hub, name, address, port, data and the way NoteHop runs stay as they are. It never starts with an empty database next to an existing one without asking.
- **Installing on your own server: a site name may have any character.** With an apostrophe or an ampersand in the name the server did not start.
- **Installing on your own server: deploy/install.sh stops when the database cannot be copied.** It went on and restarted with the new version. Its messages are in English now.
- **Installing on your own server: a damaged database is noticed.** notehop backup copied it without a word, with parts of notes missing. update.sh now uses that command when the sqlite3 tool is missing.
- **Installing on your own server: uninstall.sh deletes only NoteHop's own files.** With --purge it deleted the whole data folder, with everything else in it. It now names each file before it asks, and lists what stays.
- **Status page: the right version after update.sh with Docker.** It kept showing the version that was installed first.
- **Installing on your own server: no update without a copy of the database.** update.sh and joining a HOP hub went on when the copy failed. They stop now, check the copy, and include what was written last. They say that there is nothing to copy only when that is certain, also when the database is in a Docker volume.
- **Installing with Docker: the server starts.** A new install could not write to its data folder and stopped at once with "unable to open database file". It now runs as the owner of that folder. If yours does not start, run install.sh again.

## [1.7.0] - 2026-12-27 - Folders and tags, a QR code for each note and Undo after deleting

You can sort notes into folders and tags, show a note as a QR code, link your HOP ID to an older NoteHop account, and undo a delete for a few seconds.

### Added

- **Folders and tags in My notes.** Tick the box in front of notes to pick them, then move them to a folder, add or remove tags, export them or delete them together (with Undo, like a single delete). Two new filters show one folder or one tag, and a note's folder and tags appear under its title; click one to filter by it. Folder and tag names are stored on the server as plain text, also for private notes, and the dialog says so.
- **QR code on the note bar.** A QR button next to Copy (and in the bottom bar on phones) shows a QR code of the link you opened the note with, so someone next to you can open it on their phone. It holds the note's key when the note has one, never your owner key.
- **Link my HOP ID.** If you have a NoteHop username and password on a NoteHop that belongs to HOP ID, the Security page can now link your HOP ID to that account. You sign in at HOP ID, the page shows which HOP ID came back and asks for your NoteHop password, and nothing changes before you confirm. Afterwards you sign in with HOP ID, your password opens your private notes as the vault key, and your notes, links and recovery codes stay. A HOP ID that already has its own NoteHop account is refused with the reason; accounts are never merged. Signing in with the old username afterwards says to use HOP ID.

### Changed

- **"Part of HEL.ink".** The footer and the dashboard menu now say "Part of HEL.ink" instead of "Part of Hop Easy Link". The name and the Announcements link go to the HOP ID site this NoteHop is connected to; a NoteHop without one shows the name without a link and no Announcements item.
- **Plainer words under the editor.** The settings buttons now say what they mean: "Who can read it: only people with the link" (instead of "Type: Encrypted"), "People with the link can: View only" (instead of "Readers"), "Can be opened" and "Deleted automatically". The storage line reads "Attachments: 0 of 20 MB used".
- **Your own notes open for reading.** When you open a note you own, you now see it the way people with the link see it, with an Edit button in the bar (in the bottom bar on phones). A note you just made, an empty note, and a note everyone may edit still open straight in the editor.
- **Writing on a phone.** When the screen gets narrow after the page has loaded (a phone turned upright, a smaller window), the editor switches from Side by side to Write, so the text box is no longer squeezed next to an empty preview. The row of note kinds above the editor now fades at the edge to show that it scrolls.
- **Undo after deleting.** Deleting a note from its page now takes you back to My notes (or to the list of notes on this device when you are not signed in) with a "Note deleted · Undo" message, instead of the home page. Deleting from My notes offers the same Undo. The note is removed for good after eight seconds, or straight away if you leave the page.
- **My notes is one list.** Encrypted notes are now listed together with basic notes, each with a small lock. If your vault is locked in this browser, the page says how many private notes are waiting and offers Unlock, instead of "No basic notes yet. Write the first one". A new note started from here is private unless you choose otherwise, as everywhere else. A new Private filter shows only the encrypted ones, and the Code, Snapshots and On this device filters are here too. The Vault page still lists only the encrypted notes.
- **Sort.** My notes can be sorted by recently changed, newest, recently opened or title. The choice is kept in this browser.
- **Export.** Export now includes your encrypted notes when the vault is open. When it is locked, the message says how many were left out and that unlocking the vault includes them.
- **Unlocking with a NoteHop password.** If you signed in with a NoteHop username and your notes are locked in this browser, Unlock now opens a short card that asks only for your password and brings you back. Before, you landed on the same Sign in page a visitor sees, next to your own avatar.
- **Reserved usernames.** When a username is kept for the site (like admin, help or support), the message now says so and suggests one that works, for example "admin_notes". The settings reference no longer suggests a reserved name as the admin example.
- **Sign-in button.** When the site owner has not set a name for the account server, the button now says "Continue with HOP ID", like the other HOP apps, instead of "Continue with SSO". The link to the older sign-in now says what it is: "Sign in with a NoteHop username (no HOP ID)".
- **Installing on your own server.** The installer now asks whether NoteHop should join a HOP hub you already run or install a new HOP hub together with NoteHop, and you can pick other apps to add. Installing NoteHop on its own (--hub standalone) is no longer offered, and that option now says what to use instead. NoteHop registers itself at the hub with php artisan hop:app-add and joins family.list, so there are no tinker lines to type and no hub .env to edit by hand. When an install that used to run on its own joins a hub, the installer first says what changes for signing in and copies the database. Updating keeps a standalone install running and offers to join a hub, and uninstalling takes NoteHop off the hub.

### Fixed

- **Import in My notes.** Importing an export file now puts each note back in its folder with its tags. A file that is not a NoteHop export now always says so, instead of showing a technical error, and an empty or broken row in the file no longer stops the rest from being imported.
- **Nearby devices on a phone.** A long device name without spaces now wraps onto the next line, so the page no longer gets wider than the screen.
- **Tags dialog in My notes.** The Tags dialog no longer shows a Folder name box that did nothing; moving notes to a folder stays under Move to folder. Long folder and tag names now fit on a phone screen, in the filters and in the dialog.

## [1.6.0] - 2026-11-16 - A Feedback link

You can now send feedback or report a problem from NoteHop, without writing an e-mail.

### Added

- **Feedback link.** The dashboard menu now has a Feedback item right under Help, and everyone else finds one in the footer of every page, on the FAQ and on the Contact page. It opens the HOP ID feedback form in a new tab, so nothing you were writing here is lost. NoteHop itself gets nothing from that form. The link only tells the form that you came from NoteHop, which screen it was and which version is running; it never includes the address of a note, because that address is the way in to the note. If this NoteHop is not connected to a HOP ID site, the link is not shown.
- **Privacy page.** One new sentence explains that the Feedback link opens a form on the HOP ID site this NoteHop is connected to, that NoteHop receives nothing from it, and where that form's own privacy rules are written. The page appears in all nine languages. NoteHop still has no account tracking, no ads and no trackers: the form opens only when you click the link.

## [1.5.1] - 2026-11-16 - Clearer search results

Every public page now has its own short description for search engines.

### Fixed

- **Search results.** Every public page now has its own short description for search engines, in all nine languages. The Changelog page had none, About, Features and Contact had descriptions too short to be useful, and a few descriptions in German, Indonesian, French and other languages were so long that Google cuts them off. The home page and the New note page also shared one identical description, so they now have their own. Visitors see this text under the page name in search results, so a clear one helps people pick the right page. Nothing changes on the pages themselves, and notes are still never listed in search results.

## [1.5.0] - 2026-11-14 - Passwords on basic notes and a calmer sign-in

A basic note can now be locked with a password, and the sign-in page leads with HOP ID.

### Added

- **New note.** A basic note can now have a password. Readers need the link and the password, and the short link with a name works too. The page says plainly that this locks the note but does not encrypt it, so the server can still read the text. Before, a password was only possible on encrypted notes, which left named links with no lock at all.
- **Locked notes elsewhere.** A basic note with a password is also closed on the plain-text address, the mock API, over SSH, in the version history, in the list of suggestions and in the offline copy, and it can no longer be put on your public page. Wrong guesses are counted, and after ten wrong ones in a minute from one address (or two hundred in an hour for the note) every attempt is refused for a while. This is so that a password on a note the server can read is a real lock.
- **My notes.** A locked basic note shows a Password label, and its Edit button lets you choose a new password. After a vault reset the old password is gone with the vault, so this is the way back into your own note. Without it the note would stay locked for everyone, you included.
- **Dashboard home.** One announcement from the HOP ID hub can show at the top, under the notice from the site itself. You can close it for a week; an important one cannot be closed. NoteHop asks the hub from the server, about every five minutes, and sends nothing about you or your visitors.

### Changed

- **Sign in and sign up.** With a HOP ID hub, the page now shows one big HOP ID button. The older NoteHop sign-in form and its sign-up link are folded behind one small line, so accounts made here before still get in. The page had three ways in at once, which confused people.
- **Reset vault.** It now asks you to sign in at HOP ID again first, and only goes ahead when HOP ID confirms that sign-in happened in the last few minutes. If the hub cannot confirm it, nothing is deleted and the page says so. The reset cannot be undone, so a session that was only kept alive quietly should not be enough.
- **Control center.** The reset vault action there now deletes the account's encrypted notes, like the reset on the Security page does. Before, it only cleared the key check and left notes behind that nobody could open.
- **Sidebar and colours.** The signed-in sidebar now ends with Help, Terms, Privacy, Changelog, GitHub and Announcement, one per line. NoteHop has a new default look, Mist, with soft blue-grey backgrounds as well as accents; you can switch to Sand or the old Classic look under the sidebar, and the choice is kept in a cookie shared with the other HOP apps instead of only in this browser. The sidebar also scrolls on short screens instead of cutting its foot off.

### Fixed

- **Notes saved from an old page.** A page opened before a vault reset no longer overwrites the sealed owner data of a note when it saves; the text is still saved. The old page used a key that no longer exists.
- **Taking a note over.** Snapshots made before a note had an owner now get the new keys too, so the old owner link stops working on them.
- **Attachments.** One address can no longer take every upload slot with slow uploads, and the nginx example now buffers uploads explicitly.

## [1.4.0] - 2026-11-14 - Reset vault and a tidier dashboard

A way out for people who lost their vault key, and a calmer signed-in area.

### Added

- **Security page.** A HOP ID account that forgot its vault key and has no recovery codes can now start again with "Reset vault". It deletes everything the old key protected (encrypted notes with their attachments and share links, margin notes and recovery codes), keeps your basic notes, signs the other devices out and lets you set a new vault key straight away. It asks in two steps, first showing how much will be lost and then asking you to type RESET, because there is no way back, and it only runs for a sign-in that HOP ID confirmed in the last few minutes. NoteHop never held the key, so giving up the old encrypted notes is the only way to a new one, and people who lost the key were stuck before.
- **My notes.** The home of the dashboard now shows your basic notes straight away, without asking for the vault key, and a Vault button (also in the sidebar) leads to the encrypted ones. The ten filters became the five that mean something for a list of basic notes. Most people care about their basic notes first, and they had to unlock the vault just to see them. A new note started from here begins as a basic note.
- **My notes, Edit.** A basic note whose owner link is not on this device now has an Edit button. After you confirm, it gives the note new editing keys, so you can edit it without the vault. Older owner links and edit links you gave to other people stop working, because they depend on the old keys; reading links keep working. Before, losing the vault meant losing the ability to edit your own basic notes.
- **Colours.** Two softer colour palettes, Mist and Sand, can be chosen from the language menu next to the classic one, which stays the default for now. Many people found the bright green to purple buttons too loud.
- **Editor.** Inside the dashboard every note editor has a full screen button that hides the sidebar and the top bar, and Escape leaves it. Writing needs more room than the dashboard frame leaves.
- **Web notes.** The divider between the code and the result can be dragged (or moved with the arrow keys) to make the result bigger or smaller, and the list of files can be shown as a row above the code instead of beside it. Both choices are remembered in your browser and do not apply on phones, where the panes are stacked.
- **Attachments.** One note can now hold up to 20 MB of attachments in all (before, 5 MB), and one file may use all of it, while one account holds at most 100 MB over all its notes. The editor shows both numbers apart, for example "This note: 3 of 20 MB, Your account: 40 of 100 MB", because the old single line read as if 100 MB belonged to each note. Reported by a user.
- **Dashboard home.** A card at the top can show a notice from the people who run the site, such as planned maintenance. Close it and it stays away for a week; when there is no notice there is no card. Every dashboard in the family now has a place for announcements.

### Changed

- **New note page.** Code and Web are no longer in the "start from" row. They are formats in the editor's own Format menu, next to Plain and Document, and choosing one lets go of the starter that was lit. The same choice used to sit in two places that could disagree.
- **Nearby devices, Compare texts, How it works and FAQ.** Signed-in people now open these inside the dashboard, with the sidebar in place, instead of landing on a public page with a different top bar.
- **Back links and the logo.** When you are signed in, "Back to NoteHop", the logo and the way out of an error page lead to your dashboard instead of the public home page. Visitors without an account still go to the home page.
- **Sidebar.** "Part of Hop Easy Link" now sits at the bottom left of the sidebar, as in the other HOP apps, and is no longer repeated in the page footer.

### Fixed

- **Main buttons.** The gradient of the main buttons is now laid out once over the whole button instead of on its inside, which could repeat its start under the 1 px border at the right end. The classic colours are unchanged; the new Mist and Sand palettes are the softer alternative.
- **Reset vault on other devices.** A device that still held the old vault key after a reset used to sign back in and quietly mix notes sealed with the old key and the new one. The vault now has a generation number, and a key from an older generation is dropped at once, so you are asked for the new key. Also, a reset no longer works from a sign-in that HOP ID has not confirmed recently, even when HOP ID cannot be reached.
- **Top bar on small screens.** On phones the buttons of the public top bar wrapped onto a second line and covered the page below. They now stay in one row; the help menu moves into the menu behind the burger button on the narrowest phones, and nothing overlaps in any of the nine languages.
- **Nearby devices.** The pairing code box showed only five of the six digits. It is now wide enough for all six on every screen.

## [1.3.1] - 2026-11-12 - Search engines, buttons and a shared look

### Fixed

- **Main buttons.** The main buttons no longer show a bright line on their right edge. The colour gradient was repeating underneath the border.
- **Web notes.** The result box now says what it blocked, such as pictures, scripts or fonts the code asked for from the internet, so a note that looks empty explains why. The box itself stays sealed. Blocked requests used to fail without a word.
- **Language choice.** The language you pick is saved once per visit instead of twice. Nothing changes on screen.
- **Search engines.** Only the public pages (home, new note, the info and tool pages) can appear in search results. Notes, links, accounts and every other page tell search engines to stay away, so private content is never listed.

### Changed

- **Light or dark theme and language across HOP apps.** The theme and language you choose are now shared between the HOP apps, so you set them once and every app follows. Copies installed on your own server are not affected.

## [1.3.0] - 2026-11-12 - Command line, attachments and quick presets

### Added

- **Command line.** The notehop get command can read the note link from standard input, so it can follow notehop new in one line.
- **Command line.** A new decrypt command opens a saved note file offline, without contacting any server.
- **Downloads.** Programs for Linux, macOS and Windows are now built and attached to each release together with their checksums, so people can install without building them.
- **Secret message and Time capsule.** Two addresses open the new-note form with the setting already chosen: a message that can be read once and is gone after a day, and a note that opens on a date you pick. Both are in all nine languages and linked from the home page tour.
- **Attachments.** The person who runs a server can now choose how long attachments are kept and how much one signed-in account may hold (100 MB by default). Over the limit an upload is refused with a clear message in nine languages, and the editor shows how much of your share is used. This stops one account from filling the disk.

### Changed

- **Attachment notices.** The FAQ and the "attached" and "expired" messages no longer promise exactly 24 hours, because the person who runs the server can change it.

## [1.2.0] - 2026-11-11 - Account switching, a guest limit and PayHop

### Added

- **Creating notes without an account.** One address can create a limited number of notes per day without signing in (200 by default). People who are signed in are never counted, and over the limit the message is shown in nine languages. This keeps the service usable when someone floods it.
- **HOP family.** PayHop joins the family list, the home page tiles, the README tables in all nine languages and the documentation site. The shared fonts, tiles and app marks, including BioHop's new mark, come from a newer shared version.

### Fixed

- **Switching HOP ID account.** Switching to another account at the hub no longer leaves the previous account signed in here. The first page you open afterwards quietly checks with the hub: the same account carries on, another account replaces the old one, and with no hub session you are signed out of the dashboard while public pages stay open. If the hub cannot answer, nobody is signed out or sent away.

### Changed

- **Link names.** The names secret, embargo and send are reserved for the site.
- **Writing help.** The translate menu no longer offers Arabic, which the site does not support.
- **Search engines.** The sitemap lists only the public pages, never a note, profile or link name. Notes made over SSH count toward the guest limit too.
- **Home page.** The family tiles stay in one row of five down to narrow windows, the main button reads "Try a demo", and the repeated feature pictures are gone.

## [1.1.0] - 2026-11-10 - A clearer dashboard and shared dialogs

### Added

- **Footer.** Every footer starts with the HOP ID mark and "Part of Hop Easy Link", linking to the hub.
- **My notes.** A reminder card appears while the account has no recovery codes, explaining what is at stake and offering a button to make them. You can hide it for a week, and it disappears for good once the codes exist.
- **HOP family.** FileHop, the sixth HOP app, appears in the dashboard sidebar, the app switcher, the footer and the README and documentation tables.
- **Note picker for other apps.** BioHop can show a signed-in member's public notes so they can be chosen from there. Encrypted notes, notes with a content warning and notes meant to burn after reading are never offered.

### Changed

- **Every page.** All buttons, fields and menus follow the shared HOP control standard: one corner shape, three heights, at least 44 pixels on touch screens and readable text in fields on phones. Buttons are as wide as their text and no longer stretch across dialogs.
- **Questions and confirmations.** Deleting or confirming now uses the HOP family's shared dialog, with a red button that names what will be deleted, Cancel selected first, Escape to cancel and the focus returned to where you were. If the shared dialog cannot load, the browser's own dialog is used instead.
- **New note page.** One editor and one row of settings, each reading "name: value": type, password, delete, opens and readers. The password and the view limit have their own settings, a setting that cannot be used explains why, and the Create button sits next to a sentence saying what the link will do. If you are signed in with the vault locked, the page says so before the note is made and lets you unlock without losing the draft.
- **Signed-in pages.** New note and Security use the same frame as My notes, with the sidebar and the HOP family. The public top bar keeps New note, My notes, Compare texts and Nearby devices, and puts How it works and the FAQ behind one help button. Working pages end in a one-line footer.
- **Header and footer.** The app name is real text in the app's own typeface, and the family marks are updated.
- **Home page.** The "everyday uses" boxes and feature screens use the shared grid, so every row is full.
- **Reports.** A report pasted with a note key in an unusual form now loses the key too, including reports already stored.
- **Self-hosting.** The sample settings file lists every setting, a test keeps it complete, and the dry run of the installer no longer creates folders.

### Fixed

- **My notes.** The list no longer shows a dead "Locked" row for every note the vault cannot open. A basic note is listed by its name with a working link in every state, and an encrypted one says why its title is hidden and how to fix it: unlock, enter the key again, or save the keys from the device that made the note. The page says whether the vault is open and lets you lock it again without signing out. Search, to-dos, links, code, the graph and export work for basic notes without the vault and say how many locked notes they left out. Names of notes remembered on this device are grouped separately, and "account key" is now called "vault key" in all nine languages.
- **Decoy password.** A decoy password now looks exactly like a stranger's view, even for the owner. It used to give itself away, which is the one case where it must not.
- **Dialogs and menus.** Menus and drawers close with Escape and give the focus back, and the Share dialog's tabs fade at the edge on a phone to show that they scroll.
- **Sign-in form.** The local sign-in form says it needs a NoteHop username and not an email address, and points to "Continue with HOP" when an email is typed.
- **Wording.** Small copy fixes, such as "Enter the password" and counts that read correctly for one.
- **Family tiles and sign-out.** The home page tiles all assemble, the footer no longer repeats the language list, and signing out of a HOP ID account returns you to NoteHop.
- **Changelog.** The changelog page lists every merged change again.

### Security

- **Note picker.** The note picker used for BioHop now has a secret of its own, so a leak on this server can no longer forge a sign-in for BioHop.

## [1.0.0] - 2026-11-04 - First stable release

NoteHop has been public since 2026-10-27; this is the point where the features below became the base that later releases build on.

### Added

- **Notes.** Notes are locked in the browser by default, and the key stays in the link after the hash sign, so the server only stores text it cannot read. A basic note, readable by the server and with a link name you choose, is the other choice, and the owner can convert a note either way.
- **Editor.** Markdown with a slash menu, checklists, polls, forms, tables and diagrams, three note types (Plain, Document, Code), website notes that run in a sealed frame without internet, encrypted attachments that last one day, live editing with chat, and nearby devices.
- **Sharing and privacy.** Links with their own rights, owner links, copies frozen in time, delete after reading, expiry dates, decoy passwords, network allow lists, time capsules and sign-off.
- **Accounts.** One account for every HOP app through HOP ID, with recovery codes and a Security page to change the password. Notes also work without an account.
- **Help with writing.** Optional summarize, rewrite, translate and spelling help, using the browser's built-in AI or your own key.
- **Nine languages.** The interface, the READMEs and the documentation site are in English, Chinese, German, Indonesian, Japanese, Portuguese, Spanish, French and Russian.
- **Self-hosting.** One command installs, updates and removes NoteHop. It is a single program with a small database and daily backups.
- **Developer tools.** A command line, raw text addresses, a mock API, webhooks in and out, SSH, a Telegram bot and an installable app.

### Fixed

- **Reports.** A report no longer keeps a note's key, and it keeps only a scrambled form of the reporter's address.
- **Sign-in.** A sign-in for a suspended account is refused, and after signing in only addresses on this site are followed, which closes a way to be sent to another site.
- **Errors.** A page that fails now says so with an error instead of showing half a page, and a mistyped command no longer starts the server.
- **Deleting.** Deleting a note, an account or an expired note also deletes its attachments, and link names of deleted accounts stay reserved.
- **Live editing.** People are disconnected when a note is deleted or expires, and a person joining just as the last one leaves can no longer end up alone.
- **Settings and accessibility.** The "More settings" panel is a proper dialog, contrast is readable, controls are big enough on phones, and icon buttons have names.

### Security

- **Backups.** Backup files can be read only by their owner.
