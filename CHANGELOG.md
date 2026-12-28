# Changelog

What changed in PixelHop, newest release first. Each entry says what changed, where you see it, what it means for you and why it was done. Technical notes live in the GitHub release of each version.

## [Unreleased]

## [3.16.0] - 2026-12-29 - Big pictures, private details, and steadier uploads

One API key from HOP ID now works in PixelHop too, limits count for the whole account, and a file you delete or lock is gone from browser and CDN copies at once.

### Added

- **API, keys from HOP ID.** A key you make at HOP ID (it starts with hlk_) now works here. Its scope decides what it can do: pixel:upload only uploads, pixel:read lists and reads your files, pixel:write uploads, edits and deletes. The first use sets up your PixelHop account if you never opened PixelHop. When HOP ID can't be reached, a key used in the last 10 minutes keeps working, and others get "try again in a minute" instead of "wrong key".
- **API, limits per account.** All keys of an account together may send 60 requests a minute and 600 an hour, of which 30 and 300 may be uploads or changes. Every answer says what is left in the RateLimit headers, and a refused call says how long to wait. Using the site in your browser is not counted.
- **API, hidden files.** The list of your files now says which ones the moderators removed, and which content warnings a moderator set.
- **Album page, album editor, trash and public profile.** A list with more files than fit now ends with "Show more" and says how many you are looking at, such as "Showing 200 of 450 files". Before, an album page and its editor stopped at 200 files, the trash at 200 and a public profile at 120, and nothing on the page let you reach the rest. "Copy all links" on an album also takes every file. All nine languages.
- **Uploading a video or PDF.** If the server cannot store a file at that moment, the upload tries again a few times and then shows a "Try again" button. The file itself is not sent a second time. Before, you had to start the whole upload over.
- **Updating your own server.** update.sh has a new option --no-backup, which goes on when no copy of the database can be made.

### Changed

- **Settings, API keys (HOP ID accounts).** New keys are made at HOP ID: the button opens the right page with upload access ticked. Paste the key back in Settings to download a ShareX config with it; the key stays in your browser. Keys you made here before keep working and can still be deleted here.
- **Settings, API keys (accounts without a HOP ID).** You can now have up to 10 keys (before: 20). If you have more, they all keep working, but you can add one only when you are below 10.
- **API page.** The whole page is now in all nine languages; before, its text was English only. It lists what each kind of key can do, the limits of this server and the headers that report them, and says what deleting or restoring the same file twice does. It also names the upload fields and calls that were missing, such as content warnings, a note, adding to an album, your files for other pages and the check whether uploads are open. The OpenAPI file has them too. In the tables, a word in the first column is no longer cut in two on a phone.
- **Command line, pixelhop login.** It accepts keys from HOP ID, and keys that can only upload. Before, an upload-only key was refused although pushing files with it worked.
- **Uploading the same file again.** You get the old link only when the new upload asks for the same things. With another expiry, album, content warning or profile setting, or when the old one is private or has a password, the file gets a new link. Before, "Delete after 1 hour" on a file you already had gave you the old link, which never expired.
- **API, deleting a file twice.** Deleting a file that is already in the trash now changes nothing and answers 200, so a script that repeats a call does not lose it. Before, the second call removed the file for good. Add permanent=1 to do that.
- **All pages, loading.** Styles, scripts and the pages for visitors without an account are now sent compressed, about a quarter of the size, also on a server of your own without a CDN.
- **Settings, "Export my data".** account.json now also has the tags, content warning and expiry of each file, and the description, note, cover and content warning of each album.
- **All pages in Indonesian.** Every page, message and help text now says "kamu". Before, some said "Anda" and some "kamu", at times on the same page. The legal page stays formal.

### Fixed

- **Uploading while somebody else has a slow connection.** Uploads no longer wait for each other. Before, one person sending a file slowly held up the uploads of the whole site.
- **Uploading several files.** When one of two files with the same name is refused, the other one now shows its link. The progress bar goes away when files are refused, and each refused file says why.
- **Batch.** A picture the server refuses is now marked with the reason. Before, it said "Uploaded" although the album did not have it. Batch also tells you when it leaves pictures out because there are more than 200, and shows the album link when the connection breaks half way.
- **Studio, tools on the server.** If you open another picture or change it while the server is working, the old picture no longer comes back. The button is off until the answer is there, so a double click no longer uses up two of the day's uses. When an upscale fails, your picture keeps its size.
- **Studio, format.** A PNG that you only crop or turn is saved as PNG again. Before, it became a WebP unless you chose another format.
- **Studio without a mouse.** You can now type the part to crop or hide in numbers, and screen readers say the name of every slider and field.
- **Settings, "Do not let other websites show my images".** A link to your file that somebody follows from another website now opens, as the settings and the help say. Showing the file inside another website stays off.
- **Big pictures, resizing by address and profile photos.** The memory for a picture is counted before it is opened, so many big ones at once now wait for their turn, and after 45 seconds the site asks you to try again. A photo taken sideways needs far less memory than before. Kinds of files that take much more memory have a lower limit: a 16-bit PNG may have 67 megapixels, other pictures 80 as before.
- **Resizing by address.** Adding ?w= to the link of a WebP picture now works on servers without the AI service too; you get a JPEG, or a PNG when parts are see-through. A picture keeps its 24 newest sizes, and asking for another one always works. Before, it was refused once there were 24.
- **Photos taken sideways.** They keep their colour profile when they are turned upright, so photos from an iPhone keep their full colours.
- **Page of a picture, "Removed".** It now lists the hidden data that was taken out, in your language. Before, the list never appeared.
- **Running install.sh again.** It now keeps the port, the folder of your files, the site name, the way it runs and the hub of the install that is there. Before, "./install.sh -y" ignored the hub you had joined and started to install a new, empty one next to it. An option without its value now says so.
- **Installing or updating while the disk with your files is not connected.** install.sh and update.sh now stop and say where the database should be. Before, they could start PixelHop with an empty one. The same goes for --data with a folder that does not hold your database, and for a Docker volume of your own. The systemd service waits for that disk when the computer starts.
- **Changing how your own server runs.** "./install.sh --run docker" over an install that used start.sh or systemd, and the other way round, now keeps the database and the port. Before, Docker started with an empty database.
- **Installing on your own server.** install.sh, update.sh and uninstall.sh no longer end without a word when there is no settings file yet.
- **Removing PixelHop from your own server.** "uninstall.sh --purge" now deletes only what PixelHop made, by name, and tells you first what goes and what stays. Your own files in the data folder stay, and the folder itself is removed only when it is empty.
- **Installing in a folder with a space in its name.** The commands that install.sh, update.sh and uninstall.sh print now work when you copy them, and so does the systemd service.
- **Joining a hub, updating and removing on your own server.** install.sh no longer calls a hub of the right version too old now and then. update.sh always lists the files you changed before it stops, and uninstall.sh always tells you about the systemd service.
- **Installing while PixelHop runs.** install.sh now tests the program it has just built, on another port when yours is taken, and says that the old one goes on until you start it again. Before, an answer of the old program counted as a good test.
- **Updating with Docker.** update.sh now waits until the new version answers, and stops with a message if it doesn't. The status page names the new version; before, it kept the one you installed first.
- **Site names and settings with special characters, on your own server.** install.sh and update.sh now keep a name such as "Tom & Mia's" or a secret with $ or a backslash as you typed it. Before, start.sh could stop on such a line, or the value changed when you ran the script again.
- **Comments in the settings file of your own server.** When install.sh or update.sh changes a setting, it now changes the line in use. Before, a comment above it that began with the name of the setting was replaced, and the setting kept its old value.
- **Signing out on your own server.** With a hub without https, such as http://localhost:8000 or an address in your home network, signing out now goes through every app. Before, it stopped at PixelHop. On a domain like example.co.uk, a prepared sign-out link can no longer send you to somebody else's site.
- **Signing out, what stays on the device.** Files you uploaded with your account are no longer listed under "Uploaded from this device" after you sign out. What you uploaded without an account stays there, with its delete link.
- **Signing out, other tabs.** A tab that still shows your account now notices that you signed out, here or at HOP ID, and goes to the sign-in page. A picture that is open in the studio stays open.
- **PixelHop as an app on your phone.** The page that says there is no connection is now in your language and has a "Try again" button. It also comes after four seconds when a connection hangs; before, the screen stayed empty. The shortcuts of the app icon are in your language too.
- **Album editor and file details, open in two tabs.** Saving now sends only what you changed, so an older tab no longer undoes what you saved in another one. In the album editor, if both tabs changed the same thing, you are asked before it is written over. A picture that you made private in one tab stays private when you save a new title in another.
- **Album editor and My albums on a phone.** Long button labels no longer push the page sideways in French, Russian, Spanish and Portuguese.
- **Album ZIP.** A long title in Japanese, Chinese or Russian is no longer cut inside a letter, which made the name of the file unreadable.
- **ShareX.** The settings file no longer asks for a link to delete the upload. Uploads with a key belong to your account and are deleted there.
- **All pages, language.** Dates, error messages, the result of a webhook and the text of link previews are now in the language of the page. Before, many were in English, such as "28 Dec 2026" on a Japanese page.
- **Counting one.** It now says "1 image" or "1 file", not "1 images", in every language that makes the difference.
- **Settings, adding a webhook.** Refreshing the page after you add a webhook no longer adds it a second time. The secret is still shown once, on the API tab. You can now have up to 10 webhooks (before: 5), and sending more than 6 tests in a minute asks you to wait.
- **Trash, "Delete forever" clicked twice.** Clicking it again, or in a second tab after the file is gone, now takes you back to the trash. Before, you got a "not found" page.
- **Trash, "Empty the trash".** It now deletes every file in the trash. Before, it stopped after 200 files and you had to press it again.
- **File names with a quote.** A new file called a"b.png now gets an address that starts with a-b and keeps its real name as title. Before, the address started with a-22b. Addresses you already shared keep working.
- **Long tags saved before 3.15.0.** A long tag that was saved with a dash at its end now counts as the same tag everywhere: in the tag row, the filter and the search. Links you saved with the old spelling still open the same files.
- **Links of deleted and locked files.** Browsers and CDNs now ask PixelHop before they show a copy of a file, so a file that is deleted, made private, locked, expired or taken down is gone at the next look, in every size. Before, a copy could stay visible for up to 30 days. Files that did not change are still not sent again.
- **My albums.** The number of files no longer counts files in the trash, and the cover is a file that can be shown. Before, an album could show a deleted picture, or a broken one.
- **My files and the album editor.** A file the moderators removed is marked as hidden without a broken picture.
- **My files, tiles.** The marks for videos, PDFs, your profile and locked files now stand in a row at the top, and the name stays readable at the bottom. Before, they lay on each other.
- **Content warnings.** The card in front of a file or an album can now be read in the light theme too.
- **Studio on a laptop.** When you are signed in, the tools now stand in columns above the picture on screens up to 1360 pixels wide. Before, the picture started below the edge of the screen and slid over the buttons.
- **All pages, colours.** Links, small grey text and labels are darker in the light theme and lighter in the dark one, so they are easier to read. Links inside a sentence are underlined.
- **All pages, with the keyboard.** A clear ring now shows which button, link or field is chosen, in every theme and colour set and in the high contrast mode of Windows.
- **Screen readers.** Small pictures that are links now say the name of the file, and the upload box no longer calls itself a button that holds buttons.
- **Top bar on a phone.** The buttons lay over the PixelHop name, most of all on a site connected to HOP ID. A phone now shows only the logo.
- **Home page on a narrow phone.** In German, French, Portuguese and Russian the upload buttons stuck out of their box and the page could slide sideways. They now take two rows.
- **My files on a phone, Details view.** The page no longer slides sideways. Only the table does.
- **"pixelhop help".** It now also lists the commands login and push.
- **Running PixelHop with systemd.** The service starts again after two seconds however often it stopped, and a video converter that runs out of memory no longer takes the site down. If you copied deploy/pixelhop.service by hand, copy it again.
- **IP bans from Imperium.** A ban with an end date now ends on that date, and the list shows it. Before, PixelHop ignored the date and the address stayed blocked until somebody lifted the ban. A date that is not in the future is refused. PixelHop now also tells the control center that it knows end dates, so the form asks for one, and names the content warnings and "Take down" among what it can do.
- **IP bans.** A visitor who cut the connection at the wrong moment could switch off every ban for up to 30 seconds. Bans now stay on.
- **Suspended accounts.** When HOP ID lifts a suspension and that message gets lost, signing in now repairs it. Messages that arrive late or in the wrong order no longer undo newer ones, and a database error no longer makes PixelHop miss one.
- **Signing in with an e-mail address someone else used before.** You now get your own new account. Before, you were refused when the earlier owner's change of address had not reached PixelHop. Their files stay with them.
- **Privacy page, FAQ and Help.** They now say that a deleted file waits in your trash for 7 days, and that files uploaded without an account can have a time limit. Before, they said files were removed straight away, or kept forever.
- **Privacy page, what is removed and what is sent.** It now says that hidden data is taken out of photos and videos, while GIFs and the properties of a PDF stay as they are. It also says that background removal, face blur, the magic eraser and HD upscale send the picture to this server, that a report keeps the sender's address, and which cookies there are. The home, Features, About, Help, FAQ, studio and batch pages now say the same. Before, some of them promised that every tool worked on your device.
- **Help and Features, limits and buttons.** They now give the right size for videos and PDFs, every file type you can upload, and the names the buttons have today. Private files, content warnings, moving guest uploads to your account and the album ZIP are described too.
- **Settings, "Download everything".** The text now says that files in the trash are not included.
- **Videos and PDFs, "Show on my profile".** The choice you make in the upload box now also counts for videos and PDFs. Before, they never appeared on your profile until you edited them.
- **Album frame on another website.** If you don't let other websites show your images, the frame now shows only a link to the album, and the album page no longer offers the code. Before, the frame still showed the thumbnails.
- **README and project website.** They now give the right program size, the ways to sign in with and without a hub, and which studio tools need the server. The website says to report a security problem privately on GitHub; before, it named an e-mail address.
- **"Download all (ZIP)", ticked files and "Download everything".** The ZIP now holds every file of an album. Before, it stopped after 200 without saying so. If a file cannot be read, the ZIP has a MISSING.txt that names it with its link. If something breaks halfway, the browser now reports a failed download instead of keeping a ZIP that looks complete. A large ZIP on a slow connection is no longer cut off after five minutes.
- **Album editor, large albums.** Saving the order no longer mixes up the files after the first 200, and files you add go to the end.
- **Image page, strip of an album.** The strip under a picture now shows the pictures around it. Before, it always showed the first 50 of the album.
- **Trash, "Restore" and "Restore all".** A file you restore while the trash is being emptied, in another tab or by the weekly cleanup, keeps its file. Before, it could come back in the list and still lose its picture or video. The same goes for a guest upload you add to your account just as it expires.
- **Videos.** A restart of the server while a video is being made smaller no longer leaves it as it was. The work starts again, and a failure is tried up to three times. Before, a video from an iPhone could stay in a format that many browsers do not play. A video you delete during this work no longer leaves a copy in storage.
- **Uploading a video or PDF.** An upload now carries on after the server restarts, from the last part that arrived. Before, it failed with "this upload expired". An unfinished upload is kept for 6 hours after its last part.
- **Albums removed by a moderator.** Every file of the album is removed. Before, files after the first 200 stayed online, and the size shown to the moderator counted only those 200.
- **Updating your own server.** update.sh now stops, with the reason, when it cannot copy the database first, for example because the disk is full. Before, it showed the error and updated anyway, without a copy to go back to. It also checks the copy, and without sqlite3 it copies the newest changes too, which were left out before.
- **Running PixelHop with Docker.** A new Docker install now starts. Before, it stopped at once with "unable to open database file", both with install.sh and with the docker run command of the README. If yours does, run install.sh again. When the data folder belongs to another user, the message now says so.
- **Running PixelHop with docker-compose.yml.** With the settings of .env.example, the database and files now go into the data folder next to it. Before, they went into the container and were lost when the container was made anew. If you run it that way, save them before you update: stop the container, run "sudo docker compose cp pixelhop:/home/nonroot/data/. ./data", then "sudo chown -R 65532:65532 data".
- **Updating or joining a hub on your own server.** update.sh and install.sh now say that there is no database to copy only when that is certain. Before, they could look in the wrong folder with a Docker volume of your own or without PIXELHOP_DATA in .env, and go on without a copy. If the database cannot be found, both now stop and say where they looked. uninstall.sh no longer ends without a word in that case, and never deletes a folder it is not sure about.
- **Joining a HOP hub on your own server.** install.sh copies the database before it changes anything at the hub, says why when that fails, and now also copies the database of a Docker install. Before, a Docker install joined without a copy and without a word about it.
- **Disk space.** Temporary files that a stop or a broken upload left behind are now removed when PixelHop starts and after six hours. Before, they stayed on the disk for good.

### Security

- **Log of your own server.** The link a guest gets to delete a file is no longer written to the log in full. It works until the file is gone, so somebody who could read the log could have used it.
- **API keys.** A key no longer opens the pages of your account (dashboard, settings, making more keys, deleting the account). It works for the API only.
- **Photos with a second picture inside.** Phones can put a second picture or a short clip behind a photo, with its own location and camera details. PixelHop now removes that part, and everything else in a JPEG, PNG or WebP file that is not needed to show the picture. Before, it was stored with the photo.
- **Files already on your own server.** Run "pixelhop clean-media" once after the update to take such data out of the pictures and videos you stored before. Add --dry-run to count them first. The site can stay online, every link keeps working, and you can stop it and go on later.
- **Videos on a server without ffmpeg, such as the Docker image.** A video now loses its location, camera and dates there too, and the page shows its size. One whose structure PixelHop can't follow is refused. Before, only servers with ffmpeg removed that data.
- **Videos.** A video that does not fit in an MP4 file (some WebM and camera files) now loses its location and dates as well. If they can't be removed, the upload is refused. Before, such a video was stored as it came.
- **Signing in with Google, on a server without a hub.** When you sign in with Google for the first time and an account with your address exists already, its old password, sessions, API keys and webhooks end, and Settings tells you so. Nobody had checked that address when the account was made. An address that moved to another Google account no longer opens the account of the person who had it before.
- **Limits and blocked addresses.** A visitor can no longer pretend to have another address by sending Cloudflare's header: it counts only when Cloudflare made the connection. Nothing has to change in your nginx or Cloudflare settings. An IPv6 visitor now counts by connection (the /64 block), so changing the address inside it does not give a new allowance, and a block on one address holds for all of it.
- **Content warnings set by a moderator.** The owner of a file or album can no longer remove them, also not by uploading the file again or taking it out of the album, and the edit form says why.
- **Videos and PDFs that were taken down.** The same file can no longer be uploaded again. Before, this worked for images only.
- **Suspended accounts, files.** Unhiding one file of a suspended account no longer puts it back online before the suspension ends.

## [3.15.0] - 2026-12-27 - Album downloads, tags on every file and a tabbed album editor

Albums can be downloaded as one ZIP file, My files shows tags on every file and has new actions for ticked files, and the album editor is split into three tabs.

### Added

- **Album editor, "Add from my images".** The picker now has a search box and pages of 24, shows each file name, and lists all your files that are not in this album yet. Ticked files stay ticked while you search or turn pages, and the Add button says how many you picked. Before, it showed one unsearchable block of files.
- **Studio, "Open from My files".** When you are signed in, a new button next to "Open image" lets you search and pick a picture you already uploaded, instead of only files from your device.
- **My files, selection actions.** With files ticked, Actions now has "Move to album…" (pick one of your albums, with a search box when you have many) and "Edit in studio" (for one picture). The Details view also gets the "Edit in studio" button the tiles already had.
- **API.** GET /api/v1/images accepts kind (image, video or pdf) and not_album (leave out the files of one album).
- **Trash, "Restore all".** A new button next to "Empty the trash" brings every file in the trash back in one go (it says how many). Before, you had to restore files one at a time.
- **My files, tags on every file.** Details, Tiles, Large icons and Small icons now show each file's tags as small chips (Small icons shows the first one). Click a chip to see only the files with that tag. Before, tags were only visible in the tag row above the list and on the file's own page.
- **Albums, "Download all (ZIP)".** An album page now has a button that downloads its files in one ZIP file, named after the album. You, the owner, get every file (the first 200 in this version). Visitors get only the files anyone with the link can open (no private or password-protected files, no files with a content warning), and no button at all on an album with a content warning. Albums over 1 GB are not packed: the page says so and asks you to download the files one by one. Why: saving a whole album used to mean opening and downloading every file.

### Changed

- **Settings, Public profile (HOP ID accounts).** Your name, username, bio, website and profile setting are now shown as plain text with a lock note saying they are kept in your HOP ID, and the "Edit at HOP ID" button opens it in a new tab. Before, they looked like normal fields that silently refused typing.
- **Dashboard.** Once you have files, "My files" now comes right after a slim upload row (drop, paste, Choose files and From a link all still work), and the numbers, getting-started card and shortcuts move below it. Before, your files started about a screen down. A new account still sees the full welcome layout.
- **My files, Tiles, Large and Small icons.** Every tile now shows the file name; size, views and date appear when you point at it. On phones the All / Images / Videos / PDFs tabs wrap onto a second line instead of being cut off, and a long row of tags fades at the edge so you can tell it scrolls.
- **Image page.** The share tabs now say what each code is for: Link to file, For Markdown, For websites, For forums and Small preview (before: Direct, Markdown, HTML, BBCode, Thumb), and they wrap instead of being cut off on a narrow screen. "Metadata: clean" now reads "Hidden photo info: Location and camera info removed".
- **Albums with no files left.** An album you made yourself (from ticked files in My files, or with the API) now stays when you delete its last file, and shows "No files in this album yet" with buttons to add files, until you delete the album. Albums PixelHop made for you along the way (when you upload several files at once, or with a ticket) still go away once they are empty. Albums you already had keep the old rule. Why: an album you set up and named should not vanish because you cleared it out. API: POST /api/v1/albums takes "auto": true for an album that should go away when empty.
- **My files on a phone.** A phone now shows 24 files per page instead of 48, so the page loads faster on mobile data and the pager is closer. Pick another size in the "per page" menu and it is kept as before. Computers and tablets still show 48.
- **"Part of HEL.ink".** The last line of the dashboard sidebar and the page footer now say "Part of HEL.ink" (before: "Part of Hop Easy Link") and still lead to the HOP ID site this PixelHop is connected to. A PixelHop without one shows no such line.
- **Album editor.** The editor now has three tabs: Details (title, description, note, content warning), Files in this album (order and cover) and Add from my images. Before, everything was on one long page, more than four screens on a phone. The tabs are plain links, so they also work without JavaScript, and Save keeps everything you changed on any tab. After adding files you land on the Files tab, and an empty album opens on Add from my images.
- **Installing on your own server.** The installer now asks whether PixelHop should join a HOP hub you already run or install a new HOP hub together with PixelHop, and you can pick other apps to add. Installing PixelHop on its own (--hub standalone) is no longer offered, and that option now says what to use instead. PixelHop registers itself at the hub with php artisan hop:app-add and joins family.list, so there are no tinker lines to type and no hub .env to edit by hand. When an install that used to run on its own joins a hub, the installer first says what changes for signing in and copies the database. Updating keeps a standalone install running and offers to join a hub, and uninstalling takes PixelHop off the hub.

### Fixed

- **Uploading an empty file.** A file of 0 bytes is now refused with "zero.jpg is empty (0 bytes)." Before, the message said the image type was not supported.
- **Long tags.** A tag longer than 24 characters is now cut without a dash left at the end. Before, a long tag cut at a space ended in "-" and did not match the same tag typed shorter.
- **Trash, Restore clicked twice.** Clicking Restore again, or in a second tab after the file was already restored, now takes you back to the trash. Before, you got a "not found" page.
- **Trash page title.** The browser tab and top bar of the trash now use your language. Before, they said "Trash" in every language.
- **File names in "Add from my images" on phones.** The album editor's picker and the studio's "Open from My files" now show the file name under each picture on a phone too. Before, the rows were squeezed and the names were cut off.
- **Settings, creating an API key.** Refreshing the page after you create a key no longer creates a second key. The new key is still shown once, on the API tab.
- **Trash and hidden files.** A file the moderators had hidden now stays hidden when you put it in the trash and restore it, one by one or with "Restore all". Before, restoring it made it public again. In the trash, its card now says it was removed by the moderators instead of showing a broken picture.
- **Empty albums.** Opening an album that has no files no longer shows the "image may have expired" error page. You, the owner, now see "No files in this album yet" with buttons to add files you already uploaded or upload new ones; visitors see a short "This album has no files yet" page. Why: an empty album is not a broken link, and the empty card on My albums led nowhere.
- **HOP family links on your own server.** The HOP family menus (dashboard sidebar, app grid, footer, home page, About), the studio link "Make a QR code in LinkHop", the old /qr address and the "Part of" and Announcements links now point at the HOP ID site this PixelHop is connected to and at the apps that site lists, at their own addresses. Apps the HOP ID site does not list are not shown, and a PixelHop without a HOP ID site shows no family menus at all. Before, every copy of PixelHop linked to the public hel.ink apps, even on a private server. Why: a self-hosted family should lead to itself.
- **Edit details on an image page.** The Save and Cancel buttons now stay pinned to the bottom of the dialog while you scroll through it. Before, on a laptop screen Save sat below the edge of the dialog and nothing showed it was there.
- **Album editor and Edit details, content warning reason.** The "Reason (optional)" field in the album editor now looks like the other fields and no longer runs past the form. In both places it stays greyed out until you pick a content warning, with a hint saying so.

## [3.14.0] - 2026-11-16 - Send feedback from PixelHop

### Added
- **Dashboard sidebar.** A new Feedback link sits right under Help at the bottom of the sidebar. It opens the feedback form of the HOP ID site in a new tab, so whatever you were doing in PixelHop stays open. Why: you can now report a problem or share an idea without writing an e-mail.
- **Public pages, Help and Contact.** The footer of every public page has a Feedback link next to Help, including the pages of shared pictures and albums, and the Help and Contact pages have a Send feedback link. The link only tells the form which page you came from, such as "image page", never the address of your picture or album, so private links are not passed on. Why: visitors who are not signed in can reach the form too.
- **Terms and Privacy.** One new sentence says that the Feedback link opens a form on the HOP ID site this PixelHop is connected to, that PixelHop itself receives nothing from that form, and where to read what the form keeps. All of this is available in the nine languages.

### Changed
- **Sites that run PixelHop without HOP ID.** Nothing changes for them: without the address of a HOP ID site there is no Feedback link and no new sentence, and the sidebar keeps its six links. Why: there is no form to open.

## [3.13.1] - 2026-11-16 - Shared pictures stay out of search engines, and clearer page descriptions

### Changed
- **Shared pictures and albums.** Search engines such as Google are now told never to list your shared pictures, albums, thumbnails and QR codes, whatever the picture's settings are; before, only locked, private or age-restricted ones were kept out. Anyone with the link can still open it, and link previews on chat apps and social sites still show the picture. Pictures that were already listed drop out of search results as search engines revisit them, which can take a few weeks. Why: your pictures are shared with the people you send the link to, not published for strangers to find.
- **Site map.** The site map no longer lists individual pictures, only the public pages and profiles. Why: it should not point search engines at pages that ask them not to list them.
- **Terms, Changelog and Status pages.** Each now has its own short description in all nine languages, so that search results and link previews describe the page instead of showing a random piece of text. Several other pages had descriptions that were too long or too short in some languages; these are now a sensible length everywhere.

## [3.13.0] - 2026-11-14 - Family announcements, colour choice and text reading that stays on this site

### Added
- **Dashboard.** When the HOP family has an announcement for PixelHop, it now appears as one card at the top of your dashboard, below the site owner's own notice if there is one. You can close it for a week; an urgent one has no close button. If the announcement service is down or slow the dashboard simply shows no card and loads as fast as ever. Why: one place to announce things to everyone, in every HOP app.
- **Dashboard sidebar.** A new Colours picker at the bottom of the sidebar lets you choose Classic, Mist or Sand. The choice is remembered in your browser and shared with the other HOP apps on the same account domain, and Classic looks exactly as before. It applies to the dashboard only for now.
- **Studio and Batch.** You can now open SVG drawings. They are turned into a normal picture in your browser and carry on as a PNG, so nothing in the drawing can run. The server still does not accept SVG files, so only the PNG you make is ever uploaded.

### Changed
- **Dashboard sidebar.** The links at the bottom are now one list going down: Help, Terms, Privacy, Changelog, GitHub and Announcement, then "Part of Hop Easy Link". On a short screen the sidebar scrolls so the last line can always be reached.
- **Studio, Image to text.** The text-reading engine and the English reading model now come with PixelHop itself, so using it no longer downloads anything from other websites and works the same way for everyone. Other reading languages are offered only when the site owner has installed them; the owner adds a language with one command, and the studio then lists exactly the languages that are installed. Before, the first use downloaded the engine and about 2 to 15 MB per language from outside sites, and the language list showed 30 languages whether they worked or not. The program file grows by about 7 MB.

- **Studio, Remove background.** Background removal now always runs on the server, as the other AI tools already do, so nothing is downloaded from other websites any more and no browser permission for running downloaded code is needed. If you are not signed in, the panel asks you to sign in; on a site without an AI service it says the tool is not set up there, instead of showing a button that cannot work. The "On this device" choice is gone. Why: it needed a 40 MB download from an outside site and an AGPL-licensed library, and it made the studio's security rules weaker.

### Removed
- **Project files.** The old seven-language website builder is gone. It was no longer used and running it by mistake would have overwritten the current website with an outdated one.

## [3.12.0] - 2026-11-14 - HOP ID accounts, Edit in studio and shared files

### Added
- **Upload results, home page and dashboard.** Every picture you upload, as a guest or signed in, now has an Edit in studio button next to its links, and each picture tile in your dashboard has a small pencil that does the same. On a long list of results the button is a small pencil beside each picture's name, so the list stays short. Videos and PDFs do not get one because the studio only opens pictures. Before, you had to open the picture's own page to find Edit. The button asks the server for the file directly, so it also works when files live on an outside storage service.
- **Photo studio.** The four tools that run on the server (background removal, face blur, magic eraser and HD upscale) now show a small line such as "7 left today" under their button. The number comes from the server, so a site with other limits shows its own, and it updates after every result. Before, only a fixed note said "10 per day" and nobody could tell what was left.
- **Batch page.** The note about the AI steps now also says how many uses of each step are left today and warns you when the day's share is smaller than the number of pictures in a step you chose, so a long batch does not stop halfway without warning.
- **Developer documentation.** The API page and the machine-readable description now explain the daily share of the AI tools: what is left of it on your account and the headers that come with each result.
- **Site settings.** A new setting lets the site owner decide whether the same picture uploaded by different people is stored once. It is on by default. People who run PixelHop themselves can turn it off with the setting named PIXELHOP_SHARE_STORAGE.

### Changed
- **Settings, Profile.** If you have a HOP ID, your name, photo, username, bio and website are now only shown here, with one Edit at HOP ID button that opens your account settings. Before, you could change them here and your HOP ID changed them back the next time you signed in. People without a HOP ID, and sites that run without HOP ID, edit their profile here as before. The photo you uploaded to PixelHop earlier is no longer shown for HOP ID members, but the file is not deleted.
- **Settings, Delete.** For people with a HOP ID, the card now deletes your PixelHop pictures and profile only, and it no longer signs you out of every HOP app. It asks you to type your e-mail and then to sign in once more at HOP ID before anything is deleted. If HOP ID cannot confirm that you just signed in, nothing is deleted and you are told so. A link to delete the whole HOP ID account is added. Before, deleting here also signed you out of every HOP app and the next visit created an empty account.
- **Uploads.** When different people upload exactly the same picture, PixelHop now keeps one stored file and gives each person their own link, owner, expiry and delete link. Nobody is told that someone else had the file, and each member's storage still counts the full picture. Deleting one link leaves the others working, and the file goes away with the last one. This saves disk space. Pictures that are already stored are not merged. Taking down one link for moderation still only removes that link.

- **Sign in and Create account.** On this site the Sign in and Create account pages now hold a single card with one button, Continue with HOP ID, so you sign in the same way in every HOP app and the button is named the same everywhere. The old password form, the sign-up form and the separate Google button are gone, and the server no longer accepts them. Where you were going (the page you wanted to open) is still remembered. If you had an older PixelHop account that used Google or a password, signing in with HOP ID using the same e-mail address brings that account and its pictures back by itself. Sites you run yourself without HOP ID keep their password sign-in. Why: one sign-in is simpler and safer, and the two-step code at HOP ID can no longer be skipped.

### Security
- **Sign in.** A member who has a HOP ID can no longer sign in to PixelHop with an old PixelHop password or with the direct Google button. Before, the old password skipped the two-step code and the account checks at HOP ID. They are sent to the HOP ID button instead. Members without a HOP ID sign in exactly as before.
- **Linking an older account to HOP ID.** When an older PixelHop account is linked to a HOP ID with the same e-mail address, its old password and Google link are now removed and every browser that was signed in to it is signed out, because that account never proved who owned the e-mail address. The bio, website and username written here are no longer wiped by an empty HOP ID profile on that first link. The API keys and webhooks of that account are removed too, so the person who owns the e-mail address creates new ones. A HOP ID whose e-mail belongs to an account linked to a different HOP ID, or to another account, is refused with a clear message and nothing is changed or moved. Before, the first case silently moved the account and the second case showed a server error.
- **Old sign-in methods.** Accounts already linked to a HOP ID had an old PixelHop password or Google link left over. These are now emptied once, so they cannot be used by anyone; the pictures, albums, keys and signed-in browsers of those accounts are not touched.
- **Sessions.** Browsers that signed in to PixelHop with a password before this release, for accounts that have a HOP ID, are now checked with HOP ID again on their next visit, like any other HOP ID session.

### Fixed
- **Deleting pictures.** If PixelHop cannot tell whether another link still uses a stored picture, it now keeps the file instead of deleting it, and a deletion is no longer cut short when your browser disconnects. Before, a database hiccup could delete a file that other people's links still needed.
- **Shared pictures on outside storage.** A picture several people uploaded is now served by PixelHop itself, so one person's link address is not revealed to the others. A new upload is also no longer attached to a stored file that has gone missing.
- **Upload errors in other languages.** The refusal "sign in first" and "too fast" now answer with the right status in every language, not only English.
- **Public profile page.** For people with a HOP ID, Edit profile now opens HOP ID directly.
- **Messages in your language.** Several messages were shown in English whatever the language: the notice that a password is managed in HOP ID, the messages of the AI tools, the "file too large", "cannot read this photo", "damaged file", "link could not be downloaded" and "picture too large" messages of uploads, and a few messages of the picture API. They are now translated into all nine languages.

## [3.11.4] - 2026-11-14 - Dashboard polish

### Added
- **Dashboard.** When the site owner posts an announcement it now appears as a card at the top of your dashboard, with a Close button. A closed announcement stays hidden for a week, and comes back if the wording changes. Before, the announcement was a bar across the page that the sidebar covered, so people often missed it.

### Changed
- **Studio, Help, About, Changelog and other tool and information pages.** If you are signed in, the Back link, the logo and the Upload buttons now take you to your dashboard instead of the public home page. Visitors who are not signed in still go to the home page. People kept landing on the home page after using the sidebar, which was confusing.
- **Studio.** Opened from the dashboard, the Photo studio now appears inside the dashboard, with the sidebar and top bar around it, so it feels like part of the dashboard. On medium screens its three columns become one so the picture area stays wide enough to work in.
- **Dashboard sidebar.** The line "Part of Hop Easy Link" is now the last line at the bottom of the sidebar instead of the middle of the page footer, where it sometimes ended up in the wrong place.
- **Top bar on phones.** On a 375 pixel wide phone the top bar no longer splits into two rows, and the language, account and family menus open fully on the screen instead of running off the right edge. Reported by the site owner.
- **Changelog page.** The changelog now lists one plain-language entry per release, grouped as added, changed, fixed and so on, with a Technical details link to the full notes. Before, it listed raw code changes, which most people could not read. The page is written from this file and checked by the project's tests, so it stays readable.
- **Dashboard search.** In German and Russian the search row no longer pushes the page sideways on a phone, because its buttons now wrap onto a second line when there is no room.

## [3.11.3] - 2026-11-14 - Daily AI limit that sticks

### Fixed
- **AI tools in the Studio.** The daily limit now survives a restart of the server. Before, restarting PixelHop gave the whole day back, so the limit could be used twice. Several images sent at the same moment can no longer go over the limit, and the use is still given back when the AI service fails.
- **Settings, Security and sessions.** Trying to change the password of a HOP ID account through a hand-made request is now refused. The password belongs to the HOP ID hub, and the form was already hidden. Nothing changes and other browsers stay signed in.
- **Error pages and refused forms.** A page that does not exist, a failed sign-in or a form with a wrong value lost some of its safety and caching settings, because the answer was started too early. They now keep them.

### Changed
- **Public pages.** Visitors now always check back with PixelHop before a stored copy of a page is shown, so a shared cache can no longer show one visitor's language to the next visitor. Signed-in pages, images and the status page are unchanged.
- **AI tools.** The tools tell how much of the day's share is left, both on the result and when the share is used up, so programs and scripts can show it.

## [3.11.2] - 2026-11-13 - Settings tabs and a calmer dashboard

### Added
- **Upload progress.** One line above the results now says "Uploading 3 of 12 files, 40 percent" for the whole batch, in all nine languages. Before, only each single file showed progress.
- **Settings.** Settings is split into tabs: Profile, Security and sessions, API and integrations, Data, and Delete. Every link PixelHop gives out opens the tab that holds its card. A page that answers a form, such as a new API key, a new webhook secret or an error, now opens the tab where that form is, so a one-time key is on screen when it is made. Before, that page opened on Profile and hid the key. On a phone the tabs wrap onto two rows.

### Changed
- **Dashboard.** After an upload you stay on the dashboard. A batch of more than three files shows a banner that links to the results page, instead of moving the browser there. "Upload more" brings a member back to the dashboard uploader.
- **Dashboard.** The seven selection buttons became one quiet Actions menu: copy links, ZIP, make album, show or hide on profile, and delete. The menu returns the keyboard to its button when it closes.
- **Dashboard.** The extra row of member tabs is gone, the sidebar is the menu, and the top bar always has an Upload button. The top bar is solid and sticks to the very top edge, so page text no longer shows through or above it while scrolling.

### Removed
- **Studio.** The QR code tool is removed, because QR codes are now LinkHop's job. A copy connected to HEL.ink shows one quiet link to LinkHop's QR page. The QR code on each image page stays.
- **Explore.** The Explore page, its menu links and its sitemap entry are gone, and the old address goes to the home page. Public profiles and the option to show a file on your profile are unchanged.

## [3.11.1] - 2026-11-12 - Daily AI limit, reminders and search engines

### Fixed
- **Studio, AI tools.** The daily limit used to last only about an hour, because old counts were cleaned away too early. It now lasts the full day, and calls that fail or are refused for the file itself no longer count against it.
- **Settings, API and integrations.** HOP ID members could not see the Webhooks card although the documentation sends people there. It is back. Only the password form stays hidden, because that password belongs to the hub.
- **Studio, Watermark.** A Remove logo button now brings back the text option after a logo was chosen.
- **Studio.** Download and Upload result appear only when there is a result to save. Before they also showed in tools that make no picture, such as the color palette.
- **Studio, Magic eraser.** It no longer promises about 10 seconds. It says it can take longer when the server is busy, because it works on the server one image at a time.

### Added
- **Studio, Image to text.** A short note says that machine-read text can be wrong and should be checked.
- **Dashboard.** The "Get the most out of PixelHop" card can be hidden for a week, like the reminder cards in the other HOP apps. It comes back while steps are open and is gone when all four are done.
- **Theme and language.** Your theme and language now follow you across all HOP apps, so you choose them once.
- **Search engines.** Pages now name their one true address and, for the fixed public pages, their nine language versions, so search results show the right page in the right language.

### Changed
- **Search engines.** Sign-in, account, dashboard, trash and upload result pages, and files behind a content warning, are now kept out of search results. Public images, albums and profiles stay findable.

### Removed
- **Dashboard.** The shortcut to HEL.ink short links is gone, because short links belong to LinkHop and the sidebar already lists the HOP family.

## [3.11.0] - 2026-11-12 - Claim your guest uploads

### Added
- **Dashboard and home page.** If you uploaded files before signing in, PixelHop now says so and offers a Claim button. Claiming moves those files into your library, checks the private delete link of each one, respects your storage space and skips files that were removed, reported or have expired. Before, files uploaded as a guest stayed separate from your account after you signed in.
- **Saving from FileHop.** FileHop's "Save to PixelHop" button can now store a finished picture or PDF in the library of the signed-in person. It uses the same size limits, safety checks and storage space as a normal upload, and it stays off until the site owner switches it on.

## [3.10.0] - 2026-11-11 - Guest uploads expire, safer account switching

### Added
- **Upload page.** New guest uploads are deleted after 30 days unless the guest chose a shorter time, and the upload form says so in all nine languages. Uploads by signed-in members and files already stored are not touched. This keeps the server from filling up with forgotten files.

### Changed
- **Signing in with HOP ID.** If you switch accounts at the hub, PixelHop no longer stays on the old account. A few minutes later, it quietly checks with the hub: the same account carries on, a different account replaces the session, and someone signed out at the hub is signed out here. Uploads and downloads are never interrupted by this check.
- **Public pages.** Fixed pages such as legal, help, about and the studio now carry the site's picture, so a pasted link shows a card.
- **Home page.** The small numbered labels above the headings are gone, and the row of HOP family tiles keeps five tiles in a row down to tablet width, then wraps neatly on phones.
- **HOP family.** PayHop joins the family list, the footer, the FAQ, the README and the project website, in all nine languages. The brand fonts and pictures now come from the family's shared set.
- **Signing in with HOP ID.** The hub counts as reachable only when it really answers. While it does not, nobody is signed out or locked out.

## [3.9.0] - 2026-11-10 - Shared footer, dialogs, trash and tougher safety

### Added
- **Footer.** Every footer now starts with the HOP ID mark and "Part of Hop Easy Link" linking to hel.ink.
- **Questions and notices.** Questions such as "Delete this file?" now use the family's shared dialog instead of the browser's own, with the question and its explanation shown separately.
- **Upload result page.** A ticket's private note is shown once to its owner and stays visible only to the owner and the moderators.
- **Dashboard.** The trash has its own entry in the sidebar.
- **Interface style.** An optional Clean style with flat surfaces and quiet tables can be chosen. The usual HOP look stays the default.
- **FileHop in the family.** FileHop is listed in the sidebar, the app switcher, the footer and the About page, with its texts in all nine languages.
- **Picker for BioHop.** BioHop's "Choose from PixelHop" button can now list a member's own pictures and PDFs, leaving out anything private, protected, expiring, hidden or behind a content warning. The files stay here and the other app only keeps their address.
- **Account export, API keys and sign-outs.** API keys can be limited to uploads only, owners can refuse embedding of their images on other websites, Settings lists where you are signed in and can sign out everywhere else, and the files in your library can be exported as one ZIP.
- **Albums.** An album can be embedded on another website, and the album page copies the code.
- **Keyboard shortcuts.** Press the question mark key for shortcuts: upload, studio, dashboard, search and copy link.
- **Trash and tags.** Deleted files go to a trash for 7 days first, and files can have tags that you can search and filter by.
- **Installers.** The install script checks the computer, asks a few questions, builds PixelHop and can set it up as a service or in Docker. The update script makes a backup first, and the uninstall script keeps your data unless asked.
- **Maintenance mode.** The site owner can pause uploads while everything else keeps working.
- **Dashboard.** A "Get the most out of PixelHop" card shows four steps, with a progress ring.
- **Home page.** The part of the home page below the upload box was rebuilt with scroll scenes that show an upload, the removal of location and camera data, an album turning into five link formats and a photo that disappears when its time runs out. Everything is complete without scripts or with reduced motion.
- **Pages.** New About, Features, FAQ and Contact pages and a live Status page, all in the sitemap.
- **Content warnings.** An upload or album can be marked sensitive or adult. Visitors see it blurred and confirm before it opens.
- **Storage guard.** Uploads pause with a clear message while the server is almost out of disk space, and the upload pages check again every 30 seconds.

### Fixed
- **Home page.** All five family tiles now assemble, and the section draws every other app, FileHop included, with its name and host.
- **Signing out.** Signing out of a HOP ID account now returns you to PixelHop, and signing out at HOP ID, LinkHop or BioHop ends the PixelHop session as well. Before, the next visit signed you straight back in.
- **Changelog.** The page lists every merged change again.
- **Trash.** A file its owner put in the trash now answers as not found, and hidden media is no longer cached publicly.
- **Language menu.** It stays on the screen on a 375 pixel phone and closes with the Escape key.
- **Profile photos.** A profile photo from HOP ID or Google now shows correctly, and someone who hides their profile still sees their own photo.
- **Settings and pages.** The home page's Batch editing button opened a page that does not exist and now opens the batch page. Settings no longer offers a profile page link while the profile page is switched off. The image page no longer scrolls sideways on phones. The studio QR tool tells you when the server refuses its text.
- **Install script.** The dry run no longer creates folders.
- **GIF images.** The image page no longer says "Metadata: clean" for GIFs, which are stored as uploaded.
- **Accounts.** An account is no longer deleted when its pictures could not be listed, deleting an account also deletes its profile photo and the pictures in its trash, and deleting a picture removes its stored files first. If something goes wrong, nothing is half-deleted and the action can be run again.

### Changed
- **Header and footer.** The mark and the app name are now real text in the app's own typeface instead of a picture.
- **Controls.** Buttons and fields follow the HOP control standard: one corner radius, 36 pixel controls and capped field widths.
- **Translations.** The app, its documentation and its README come in nine languages: English, Chinese, German, Indonesian, Japanese, Portuguese (Brazil), Spanish, French and Russian. Arabic and right-to-left layout are gone, and old language codes still work.
- **Dashboard.** The signed-in pages have the same sidebar and top bar as the other HOP dashboards.
- **Speed.** Views are counted in memory and saved every ten seconds, so a popular image no longer slows the site down.
- **Private files.** Private, password-protected and expiring files are served by PixelHop itself and never redirected to public storage.

### Security
- **Media picker.** The picker for BioHop now uses its own secret. Before, PixelHop had to hold BioHop's sign-in secret, so a leak here could have forged a BioHop sign-in.
- **Profile website.** A website address that opens an encrypted NoteHop note, including its key, is refused and is never stored or shown, so a note key cannot leak through a profile.
- **Sign-in.** A sign-in for an account that is not active is refused before any local account is made, and a return address with a hidden control character is no longer followed.
- **Uploads and storage space.** A member's storage space is checked as one step, so uploads that arrive together cannot all pass the same check.

## [3.7.0] - 2026-10-28 - Links on their own host and the control center

### Added
- **Shared links.** Shared links can live on their own host, such as p.hel.ink, while the app itself moves to pixel.hel.ink like the other HOP apps. Every existing link keeps working, and a visitor who opens a shared page on the app's address is sent to the link host.
- **Control center.** The HOP control center can now look after PixelHop: it reads health, statistics, content and reports, and can suspend or warn a user, hide or delete content and change settings. Every change is written to an audit trail. The sign-in ticket from HOP ID now carries the member's role, username, bio and website.
- **Hidden images.** Images remember why they are hidden, so lifting a suspension brings back only the images the suspension hid.

### Removed
- **Admin pages.** The built-in admin pages are gone, because moderation and site settings now live in the control center. Signed-in admins are sent there.

## [3.6.0] - 2026-10-19 - Many languages in one picture

### Added
- **Studio, Image to text.** It now reads 30 languages and up to five at once, for pictures that mix languages such as an English receipt with Japanese lines. Your choice is remembered.

### Changed
- **Studio, Image to text.** Chinese and Japanese text no longer has spaces between every character.
- **Project website.** The project website is now in seven languages.

## [3.5.3] - 2026-10-16 - Upload limits per person

### Changed
- **Upload page.** Guests can upload any file up to 20 MB. Signed-in members keep 20 MB per picture and now get up to 100 MB per video or PDF. The upload box shows each person their own limits, and a guest whose file is too big is told how far signing in goes.

## [3.5.2] - 2026-10-16 - Fewer silent failures

### Fixed
- **Admin, Users.** Changing someone's storage space no longer gets lost. The value is typed in GB and a value that cannot be read is refused with a message. Every action on a user now says what happened.
- **Dashboard.** Showing, hiding or deleting many files at once reports how many worked, and files that cannot go on a profile are no longer skipped silently.
- **Error messages.** The site gives a clearer message when the server answers with an error page instead of the expected data.
- **Settings, Webhooks.** Send test with no webhook now explains that one is needed first.
- **Video and PDF pages.** They no longer advertise an embed link that did not work.

### Security
- **Settings and admin pages.** Confirmation messages come from short codes, so a crafted link can no longer put its own text on those pages.

## [3.5.1] - 2026-10-16 - Member dashboard

### Added
- **Dashboard.** Members can upload straight from the dashboard, and the links show beside the box. Number cards show files, views, albums and storage, shortcuts lead to the studio, albums, public profile and API, and files can be filtered by type.
- **Member pages.** One member menu now links the dashboard, albums, profile, studio and settings.

### Fixed
- **Upload page.** The upload box fills its column again. Since 3.4.0 it had shrunk to the width of its content.

### Removed
- **Old PHP version.** The PixelHop 2 code was removed from the project. It stays available in its own release, and old links and imports keep working.

## [3.5.0] - 2026-10-16 - One account with HEL.ink

### Added
- **Sign-in and sign-up.** When HEL.ink is connected, the email and password form here also accepts HEL.ink accounts, and signing up here creates the account on HEL.ink too, so one account works in both apps.

### Security
- **Sign-in.** An unconfirmed HEL.ink address never takes over an existing PixelHop profile with the same email.

## [3.4.2] - 2026-10-16 - Smaller QR code

### Changed
- **Image page.** The QR code is now a small row inside the details card, with a download link, so the side column no longer runs far below the image.

## [3.4.1] - 2026-10-16 - Standalone again

### Fixed
- **Upload page.** The guest note was hard to read on the box's colored border and now sits below it. Phones no longer see the Ctrl and V hint.

### Changed
- **Sign-in.** PixelHop works fully on its own. Signing in with HEL.ink is an optional add-on that stays off unless the site owner turns it on.

## [3.4.0] - 2026-10-16 - New upload page

### Changed
- **Upload page.** A shorter headline and one clear upload box. Options fold into an Options chip that shows what is set, and the ticket into a Ticket and note chip.
- **Upload results.** Results appear beside the upload box on desktop and below it on phones. Up to three files show there, and bigger batches open the results page.
- **Top bar.** The Install app button moved to the top bar.
- **Upload history.** Files uploaded from this device are folded by default and grouped by day.

## [3.3.2] - 2026-10-16 - Paste button for phones

### Added
- **Upload page.** A Paste button uploads the picture on the clipboard, for phones that have no Ctrl and V, for example a picture copied inside a chat app. A copied link is fetched like "From a link".

## [3.3.1] - 2026-10-16 - Results page for phones

### Added
- **Upload results.** After uploading several files on a phone you land on a page with just those files, their links, a Copy for chat button and, for guests, the delete links.
- **Upload page.** An Install app button appears when the browser offers it, and a hint for iPhone.

### Changed
- **Upload page.** The Ticket box is always visible for signed-in people, with a sign-in hint for guests.

## [3.3.0] - 2026-10-16 - Videos and PDFs

### Added
- **Upload.** MP4, MOV, WebM, 3GP and PDF files get a page, a preview and a link, like pictures, up to 500 MB per file.
- **Upload.** Videos lose their location data at once and are then shrunk in the background so they play on every phone, and PDFs are compressed. Both need extra programs on the server and are skipped without them.
- **Upload.** Big files are sent in pieces, so a dropped connection can be resumed.
- **Tickets and reports.** An upload can carry a ticket number and a note, and all its files go into one album with that title and note. A Copy for chat button copies the ticket, note, album link and a numbered list of every file's link.
- **Sharing.** The phone share sheet accepts videos and PDFs, and the documentation has a guide for an iPhone Shortcut.

### Changed
- **Upload page.** Upload rows stack their buttons on phones so the link stays readable.

## [3.2.0] - 2026-10-16 - Private files, albums and webhooks

### Added
- **Image page.** Images can be private or password-protected, and the file itself is locked too, so hotlinks stop working. Owners can edit title, description, visibility and profile listing, and see views per day and the sites that sent visitors.
- **Images.** An image can be resized on the fly through its address, and is cached per image.
- **Albums.** An album editor lets you change title, description and cover, reorder by dragging, and add or remove pictures. There is a My albums page and a Make album button for a selection.
- **Explore.** A page shows pictures people chose to show publicly, plus a sitemap, embed support and a public gallery for bio pages and other sites.
- **Settings.** Webhooks announce uploaded and deleted images, signed so the receiver can trust them.
- **Upload.** iPhone HEIC and AVIF pictures are converted on the server, and upload results list the hidden data that was removed.
- **Installable app.** PixelHop can be installed on a phone and accepts pictures from the share sheet.
- **Studio.** A Watermark tool in the studio and in batch, and a Hold to compare button.
- **Command line.** The same program can upload from a terminal.

### Changed
- **Old result page.** It now hides private and password-protected images.

## [3.1.0] - 2026-10-16 - Public profiles

### Added
- **Profiles.** Public profiles with display name, username, profile photo, bio and website, edited in Settings. Every account gets a username automatically.
- **Image and album pages.** They show who shared the file, with a link to their profile, and link previews say "Shared by". Owners can switch this off.
- **Profile pages.** Profile pages show only the images their owner chooses to show.

### Changed
- **Signing in with HEL.ink.** It no longer overwrites a name you edited here.

## [3.0.0] - 2026-10-15 - PixelHop rebuilt

PixelHop was rebuilt from scratch as one small program.

### Added
- **One program.** The web server, the database and the cleanup job are one file of about 16 MB, with a Docker image and service files included.
- **Privacy.** Location and camera data are removed from photos without changing the picture. Only a rotated photo is turned upright and saved again.
- **Studio.** A studio in the browser for compressing, resizing, cropping, converting, adjusting, blurring, finding colors, reading text and removing backgrounds, all on your own device.
- **Albums and links.** Albums for multi-file uploads, QR codes, Markdown, HTML and BBCode embeds, and readable links such as beach-sunset-x7Kp2Q.
- **Self-destruct and delete links.** Files can disappear after a time from 10 minutes to 90 days, guests get a private delete link, and each device keeps an upload history.
- **API keys.** Keys are stored hashed and shown once, with a one-click ShareX setup and an upload, list, rename and delete API.
- **Storage.** Local disk or any S3-compatible bucket.
- **Admin.** Overview with a 30-day chart, images, users, reports, IP bans and site settings.
- **Import.** Users and images of PixelHop 2 move over, with their passwords.
- **One account with HEL.ink.** Optional sign-in with a HEL.ink account, with sign-up, password resets, Google and two-step sign-in handled there.
- **Server AI tools.** Optional background removal, automatic face blur, magic eraser and HD upscaling, for signed-in people with daily limits.
- **Batch page.** The same steps for many images, then one ZIP or one album.
- **Bulk links.** Copy all links after bulk uploads, on albums and on old result links, plus share buttons and select-all in the gallery.
- **QR code generator.** A generator for any text.
- **Protection.** Cloudflare Turnstile, a Help page, usage and disk space in the admin and redirects for every PixelHop 2 address.

### Security
- **Upload from a link.** It cannot be tricked into reaching internal addresses, including through redirects.
- **Proxies.** Forwarding headers are trusted only from configured proxies.
- **Pages.** Cross-site requests are blocked, scripts are tightly limited and images are served in a sandbox.
- **Accounts.** Passwords use Argon2id, sign-in is rate-limited, session tokens are stored hashed, and a guard stops oversized images that unpack to enormous sizes.

### Changed
- **Studio.** The old server-side Python tools were replaced by tools that run in the browser, so server upscaling and erasing were not offered at first.
- **Database.** The old database was replaced by SQLite.

## [2.3.0] - 2026-01-03 - Readable image links

### Added
- **Image links.** New uploads get a link with a short part of the file name, such as rumah-baru_a3x9K2, so you can tell images apart from the link alone. Long names are cut at word boundaries, and copying many links shows which is which, even for guests.

### Changed
- **Old links.** Every old link keeps working, and only new uploads use the new form.

### Fixed
- **Links.** File names are cleaned better when turned into link text.

## [2.2.0] - 2025-12-18 - Views, reports and account status

### Added
- **Views.** Every image counts its views once per hour per visitor, shows the count and last view date, and galleries can be sorted by most views.
- **Reports.** Visitors can report an image as adult, illegal, a privacy problem or a copyright problem, and admins review a queue of reports.
- **Accounts.** Accounts can be active, locked or suspended, and admins can send a warning that pops up on the member's next sign-in.
- **Expiry.** Images are deleted after 90 days without views.

### Changed
- **Admin.** The gallery statistics are more compact, the image page shows view count and a report button, and the users page manages account status.

### Fixed
- **Admin.** Dialogs now look right in light mode and a dismissed report is disabled in the list.

## [2.1.0] - 2025-12-18 - Two storage providers

### Added
- **Storage.** Thumbnails and originals are kept at two storage providers, with automatic switching if one fails, and the admin shows usage for each.
- **Protection.** A firewall blocks addresses, limits request rates and spots abuse.

### Changed
- **Admin.** The admin has five menus instead of ten and a shared header, with larger gauges and progress bars for storage.

### Fixed
- **Settings and admin.** The member settings page layout and the admin page centering were corrected, and storage statistics show real usage.

## [2.0.0] - 2025-12-17 - New admin panel

### Added
- **Admin.** A new admin panel with a glassmorphism look, a dark and light switch and live server health.

### Changed
- **Admin.** The whole admin was redesigned and made responsive.

## [1.0.0] - 2025-12-16 - First release

### Added
- **Upload.** Image upload in many formats, with sign-in through Google, rate limits and abuse protection.
- **Studio.** Tools to resize, crop, compress and convert images, read text in pictures and remove backgrounds.
