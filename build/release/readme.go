package main

import "strings"

// readme is the README.txt of a ZIP: English first, German below
// (docs/release-design.md §7). {tool} stands for the tool's name.
func readme(goos string) string {
	switch goos {
	case "windows":
		return readmeWindows
	case "linux":
		return readmeLinux
	}
	return readmeMac
}

func readmeFor(tool, goos string) string {
	r := readme(goos)
	fuseEN, fuseDE := "", ""
	if tool == "turbine" {
		fuseEN, fuseDE = fuseNoteEN, fuseNoteDE
	}
	r = strings.ReplaceAll(r, "{fuse_en}", fuseEN)
	r = strings.ReplaceAll(r, "{fuse_de}", fuseDE)
	return strings.ReplaceAll(r, "{tool}", tool)
}

const readmeWindows = `{tool} for Windows
==================

This program is not signed, so Windows is cautious about it. Pick one:

1. Before unzipping: right-click the ZIP file, choose Properties, tick
   "Unblock" at the bottom, click OK. Then unzip. {tool}.exe starts
   without a warning.

2. Without that, Windows shows "Windows protected your PC" once.
   Click "More info", then "Run anyway".

3. If Windows 11 has Smart App Control switched on, it blocks unsigned
   programs outright, with no way past. The only way is to switch it off
   in Windows Security (App & browser control, Smart App Control). That
   is permanent: it cannot be switched back on without resetting Windows.

Settings and log are in %AppData%\us3 (the log is {tool}.log).
To quit, right-click the tray icon and choose Quit.


{tool} für Windows
==================

Dieses Programm ist nicht signiert, deshalb ist Windows vorsichtig. Es gibt
drei Wege:

1. Vor dem Entpacken: Rechtsklick auf die ZIP-Datei, Eigenschaften, unten
   "Zulassen" ankreuzen, OK. Danach entpacken. {tool}.exe startet ohne
   Warnung.

2. Ohne das zeigt Windows einmal "Der Computer wurde durch Windows
   geschützt". Auf "Weitere Informationen" klicken, dann auf
   "Trotzdem ausführen".

3. Ist unter Windows 11 die Intelligente App-Steuerung eingeschaltet,
   blockiert sie nicht signierte Programme ganz, ohne Ausweg. Der einzige
   Weg ist, sie in der Windows-Sicherheit auszuschalten (App- und
   Browsersteuerung, Intelligente App-Steuerung). Das ist endgültig: Ohne
   Zurücksetzen von Windows lässt sie sich nicht wieder einschalten.

Einstellungen und Protokoll liegen in %AppData%\us3 (das Protokoll heißt
{tool}.log). Zum Beenden das Symbol im Infobereich mit der rechten
Maustaste anklicken und "Beenden" wählen.
`

const readmeMac = `{tool} for macOS
================

This app is not signed by Apple, so macOS blocks it the first time.

1. Move {tool}.app to the Applications folder.

2. Open Terminal and run:

       xattr -c /Applications/{tool}.app

   Then open the app as usual. Alternatively, right-click the app, choose
   Open, and confirm once.

Settings and log are in ~/Library/Application Support/us3 (the log is
{tool}.log). To quit, click the menu bar icon and choose Quit.


{tool} für macOS
================

Diese App ist nicht von Apple signiert, deshalb blockiert macOS sie beim
ersten Start.

1. {tool}.app in den Ordner "Programme" verschieben.

2. Terminal öffnen und eingeben:

       xattr -c /Applications/{tool}.app

   Danach die App wie gewohnt öffnen. Alternativ die App mit der rechten
   Maustaste anklicken, "Öffnen" wählen und einmal bestätigen.

Einstellungen und Protokoll liegen in ~/Library/Application Support/us3
(das Protokoll heißt {tool}.log). Zum Beenden das Symbol in der Menüleiste
anklicken und "Beenden" wählen.
`

const readmeLinux = `{tool} for Linux
===============

Install the .deb or .rpm package, or unpack the .tar.gz and put {tool}
somewhere on your PATH. The packages also install a systemd user unit;
it is not switched on by itself:

    systemctl --user enable --now {tool}

With the .tar.gz, copy {tool}.service to ~/.config/systemd/user/ first
and change ExecStart to where you put {tool}.

Settings and log are in ~/.config/us3 (the log is {tool}.log).
{fuse_en}

{tool} für Linux
================

Das Paket (.deb oder .rpm) installieren oder das .tar.gz entpacken und
{tool} in den PATH legen. Die Pakete bringen außerdem eine systemd-
Benutzereinheit mit; sie ist nicht von selbst eingeschaltet:

    systemctl --user enable --now {tool}

Beim .tar.gz zuerst {tool}.service nach ~/.config/systemd/user/ kopieren
und ExecStart auf den Ort von {tool} setzen.

Einstellungen und Protokoll liegen in ~/.config/us3 (das Protokoll heißt
{tool}.log).
{fuse_de}
`

const fuseNoteEN = "\nturbine mount needs fuse3 (the packages require it; with the .tar.gz install it yourself).\n"
const fuseNoteDE = "\nturbine mount braucht fuse3 (die Pakete verlangen es; beim .tar.gz selbst installieren).\n"
