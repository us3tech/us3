package i18n

// catalogDE maps English source strings to German. Keys are the exact strings
// passed to T and Tf; TestCatalogVerbsMatchTheirKeys guards the format verbs.
//
// When a key repeats a verb type (e.g. two %d), the translation must use
// indexed verbs (%[1]d, %[2]d, ...) to bind them explicitly — verbs of the
// same type can't otherwise be told apart, so a reordered translation would
// go unnoticed. Otherwise indices are optional but allowed.
//
// The guard only checks that verbs match in type, count and binding: a fully
// indexed, type-correct translation that binds the right verb to the wrong
// meaning — swapping %[1]d and %[2]d where the key's first number means
// something different from its second — passes silently. Check the meaning
// yourself whenever you reorder. Anything that changes how many arguments a
// verb consumes, such as * width or precision, is rejected outright rather
// than analysed.
//
// parseVerbs also has a blind spot: it requires the content of %[...] to be
// digits. Anything else — %[*]d, %[x]d — doesn't match the pattern at all,
// so the whole directive becomes invisible to the parser instead of being
// flagged, and a malformed bracket index can slip past the guard if another
// verb happens to balance the count. Go itself still catches it: a bad
// index fails loudly at runtime with %!d(BADINDEX), which is why this is
// documented here rather than rejected by the checker.
var catalogDE = map[string]string{
	"token missing": "Token fehlt",

	// internal/shared/token
	"no us3 prefix":                                    "kein us3-Präfix",
	"invalid base64":                                   "Base64 ungültig",
	"blob is %d bytes, not 55":                         "Blob ist %d Bytes statt 55",
	"base64 not canonical: want %q, got %q":            "Base64 nicht kanonisch: %[1]q erwartet, %[2]q erhalten",
	"CRC wrong: %08X, want %08X":                       "CRC falsch: %08[1]X, erwartet %08[2]X",
	"unknown version %d":                               "unbekannte Version %d",
	"reserved bytes of a version 2 token are not zero": "reservierte Bytes eines Version-2-Tokens sind nicht null",
	"stream size out of range":                         "Stromgröße außerhalb des Bereichs",
	"blockSize %d out of range 128-1000":               "blockSize %d außerhalb 128–1000",
	// Identical in German: names the field, not a phrase to translate.
	"recovery %d > 100":                                     "recovery %d > 100",
	"extension %q is not three characters":                  "Endung %q ist nicht dreistellig",
	"extension %q is not three lowercase letters or digits": "Endung %q besteht nicht aus drei Kleinbuchstaben oder Ziffern",
	"seed": "Seed",

	// internal/shared/sevenz
	"a path in the folder is empty":                                 "ein Pfad im Ordner ist leer",
	"the path %q is not valid UTF-8":                                "der Pfad %q ist kein gültiges UTF-8",
	"the path %q contains a control character":                      "der Pfad %q enthält ein Steuerzeichen",
	"the path %q has a level longer than 255 bytes":                 "der Pfad %q hat eine Ebene mit mehr als 255 Bytes",
	"the path %q contains a backslash":                              "der Pfad %q enthält einen Backslash",
	"the path %q is not in Unicode normal form NFC":                 "der Pfad %q ist nicht in der Unicode-Normalform NFC",
	"the path %q has an empty level or a leading or trailing slash": "der Pfad %q hat eine leere Ebene oder einen Schrägstrich am Anfang oder Ende",
	"the path %q contains . or .. as a level":                       "der Pfad %q enthält . oder .. als Ebene",
	"the folder holds %d entries, but at most 65535 are allowed":    "der Ordner hat %d Einträge, erlaubt sind höchstens 65535",
	"the entry %q has a negative size":                              "der Eintrag %q hat eine negative Größe",
	"the empty folder %q has a size":                                "der leere Ordner %q hat eine Größe",
	"the path %q appears twice":                                     "der Pfad %q kommt zweimal vor",
	"the paths %q and %q differ only in case":                       "die Pfade %[1]q und %[2]q unterscheiden sich nur in Groß- und Kleinschreibung",
	"the empty folder %q contains %q":                               "der leere Ordner %[1]q enthält %[2]q",
	"the path %q is a file and a folder at once":                    "der Pfad %q ist zugleich Datei und Ordner",
	"the folder holds no file with content":                         "der Ordner enthält keine Datei mit Inhalt",
	"the entries are not in archive order":                          "die Einträge stehen nicht in der Reihenfolge des Archivs",
	"the archive keys are incomplete":                               "die Schlüssel des Archivs sind unvollständig",
	"the file %q changed its size after the folder was scanned":     "die Datei %q hat nach der Bestandsaufnahme ihre Größe geändert",
	"%q is not a folder":                                            "%q ist kein Ordner",
	"%q is not a regular file":                                      "%q ist keine reguläre Datei",
	"the names %q and %q are the same after Unicode normalization":  "die Namen %[1]q und %[2]q sind nach der Unicode-Normalisierung gleich",
	"the archive is not what the token describes":                   "das Archiv ist nicht das, was das Token beschreibt",
	"the archive is not what the token describes: %v":               "das Archiv ist nicht das, was das Token beschreibt: %v",
	"the block length %d is not a positive multiple of 16":          "die Blocklänge %d ist kein positives Vielfaches von 16",
	"the directory of the archive cannot be fetched":                "das Verzeichnis des Archivs lässt sich nicht holen",

	// internal/shared/yenc
	"pcrc32 %q unreadable":                              "pcrc32 %q unlesbar",
	"escape at end of line with no following character": "Escape am Zeilenende ohne Folgezeichen",
	"no =ybegin found":                                  "kein =ybegin gefunden",
	"no =yend found":                                    "kein =yend gefunden",
	"length %d, =yend says %d":                          "Länge %[1]d, laut =yend %[2]d",
	"pcrc32 %08x, =yend says %08x":                      "pcrc32 %08[1]x, laut =yend %08[2]x",

	// internal/shared/zipaes
	"salt is %d bytes, not %d":           "Salt ist %[1]d Bytes statt %[2]d",
	"writer is closed":                   "Writer ist geschlossen",
	"got %d bytes, not the announced %d": "es kamen %[1]d Bytes statt der angekündigten %[2]d",
	"segment %d":                         "Segment %d",
	"negative offset %d":                 "negativer Offset %d",
	"segment %d is %d bytes short":       "Segment %[1]d ist %[2]d Bytes kurz",
	"only got %d of %d bytes":            "nur %[1]d von %[2]d Bytes zusammenbekommen",

	// internal/shared/nntp
	"greeting 201 — posting not (yet) allowed on this connection": "Gruß 201 — Posting auf dieser Verbindung (noch) nicht erlaubt",
	"response too short: %q": "Antwort zu kurz: %q",
	"not a status code: %q":  "kein Statuscode: %q",
	"[article, %d bytes]":    "[Artikel, %d Bytes]",

	// internal/pumpwerk/daemon (aftercare.go)
	// "Aftercare.AutoRescue" stays: it names the key from pmpwrk.conf.
	"the source is gone and Aftercare.AutoRescue is off": "die Quelle ist weg und Aftercare.AutoRescue ist aus",
	"no read connection for the rescue":                  "keine Leseverbindung für die Rettung",

	// internal/pumpwerk/rescue
	"the upload has no PAR2 set":                                            "der Upload hat kein PAR2-Set",
	"segment %d lies outside the %d of the upload":                          "Segment %[1]d liegt außerhalb der %[2]d des Uploads",
	"segment %d is missing as well":                                         "Segment %d fehlt ebenfalls",
	"the PAR2 set describes %d blocks of %d bytes, the token says %d of %d": "das PAR2-Set beschreibt %[1]d Blöcke zu %[2]d Bytes, das Token nennt %[3]d zu %[4]d",

	// internal/shared/par2 (repair.go)
	"%d blocks are missing, only %d recovery blocks are left":    "%[1]d Blöcke fehlen, es sind nur noch %[2]d Recovery-Blöcke da",
	"%d blocks present plus %d missing is not the %d of the set": "%[1]d vorhandene plus %[2]d fehlende Blöcke sind nicht die %[3]d des Satzes",
	"block %d lies outside the %d of the set":                    "Block %[1]d liegt außerhalb der %[2]d des Satzes",
	"block %d counts as both present and missing":                "Block %d gilt zugleich als vorhanden und als fehlend",
	"block %d is %d bytes, expected %d":                          "Block %[1]d hat %[2]d Bytes, erwartet waren %[3]d",
	"recovery block %d is %d bytes, expected %d":                 "Recovery-Block %[1]d hat %[2]d Bytes, erwartet waren %[3]d",
	"recovery matrix not invertible: %v":                         "Recovery-Matrix nicht invertierbar: %v",
	"no Main packet, block size unknown":                         "kein Main-Paket, Blockgröße unbekannt",
	"no IFSC packet, block count unknown":                        "kein IFSC-Paket, Blockzahl unbekannt",

	// internal/shared/par2
	"group %d..%d lies outside the %d recovery blocks": "Gruppe %[1]d..%[2]d liegt außerhalb der %[3]d Recovery-Blöcke",
	"invalid parameters":                         "ungültige Parameter",
	"nBlocks %d exceeds the PAR2 limit %d":       "nBlocks %[1]d überschreitet PAR2-Limit %[2]d",
	"only %d constants exist, %d requested":      "nur %[1]d Konstanten existieren, %[2]d angefordert",
	"file name missing":                          "Dateiname fehlt",
	"encoder is closed":                          "Encoder ist geschlossen",
	"stream was %d bytes, geometry expected %d":  "Strom war %[1]d Bytes, Geometrie erwartet %[2]d",
	"not determinable before 16 KiB (so far %d)": "erst nach 16 KiB bestimmbar (bisher %d)",
	"Close() missing":                            "Close() fehlt",
	"no index set in the stream":                 "kein Index-Set im Strom",
	"offset %d: not a PAR2 packet":               "Offset %d: kein PAR2-Paket",
	"offset %d: implausible length %d":           "Offset %[1]d: unplausible Länge %[2]d",

	// internal/shared/nzb
	"group and name are required": "Gruppe und Name werden gebraucht",
	"PAR2 geometry":               "PAR2-Geometrie",

	// internal/shared/source
	"%s %d, gen %d":              "%[1]s %[2]d, gen %[3]d",
	"not found":                  "nicht gefunden",
	"%s %d in generations %d…%d": "%[1]s %[2]d in den Generationen %[3]d…%[4]d",

	// internal/shared/cli
	"host to post to":   "Host zum Posten",
	"host to read from": "Host zum Lesen",
	"port":              "Port",
	"token: %v":         "Token: %v",
	"error":             "Fehler",
	"output file (default: <name>.zip or <name>.7z)":          "Ausgabedatei (Vorgabe: <name>.zip oder <name>.7z)",
	"also fetch the PAR2 files":                               "auch die PAR2-Dateien holen",
	"connection: %v":                                          "Verbindung: %v",
	"segment %d: %v":                                          "Segment %[1]d: %[2]v",
	"\rsegment %d is in generation %d\n":                      "\rSegment %[1]d liegt in Generation %[2]d\n",
	"segment %d names begin=%d, that doesn't fit in %d bytes": "Segment %[1]d nennt begin=%[2]d, das passt nicht in %[3]d Bytes",
	"\r%d/%d segments   ":                                     "\r%[1]d/%[2]d Segmente   ",
	"%d bytes assembled, expected %d":                         "%[1]d Bytes zusammengesetzt, erwartet %[2]d",
	"%s written (%d bytes)\npassword: %s\n":                   "%[1]s geschrieben (%[2]d Bytes)\nPasswort: %[3]s\n",
	"PAR2 article %d: %v":                                     "PAR2-Artikel %[1]d: %[2]v",
	"%s (%d bytes, %d articles)\n":                            "%[1]s (%[2]d Bytes, %[3]d Artikel)\n",

	// internal/shared/cli (info.go)
	"version      %d\n":                "Version      %d\n",
	"file size    %d bytes\n":          "Dateigröße   %d Bytes\n",
	"stream size  %d bytes\n":          "Stromgröße   %d Bytes\n",
	"created      %s\n":                "Erstellt     %s\n",
	"block size   %d KiB = %d bytes\n": "Blockgröße   %[1]d KiB = %[2]d Bytes\n",
	"extension    %s\n":                "Endung       %s\n",
	// Identical in German: the label "PAR2" is a proper name, not a word.
	"PAR2         %d %%\n":    "PAR2         %d %%\n",
	"ZIP size     %d bytes\n": "ZIP-Größe    %d Bytes\n",
	"segments     %d\n":       "Segmente     %d\n",
	"article name %s\n":       "Artikelname  %s\n",
	"password     %s\n":       "Passwort     %s\n",
	"PAR2 blocks  %d data, %d recovery (M=%d), %d articles\n": "PAR2-Blöcke  %[1]d Daten, %[2]d Recovery (M=%[3]d), %[4]d Artikel\n",
	"segment 0    %s\n": "Segment 0    %s\n",
	"segment %-4d %s\n": "Segment %-4[1]d %[2]s\n",
	"The token describes a folder; its contents are only known from the archive.": "Das Token beschreibt einen Ordner; sein Inhalt geht erst aus dem Archiv hervor.",

	// internal/pumpwerk/upload
	"group and sender are required": "Gruppe und Absender werden gebraucht",
	"PAR2 encoder":                  "PAR2-Encoder",
	"ZIP writer":                    "ZIP-Writer",
	"read source":                   "Quelle lesen",
	"reopen source":                 "Quelle erneut öffnen",
	"PAR2 needs %.1f MB for one recovery block, the budget is %.1f MB":                                                     "PAR2 braucht %.1[1]f MB für einen Recovery-Block, das Budget sind %.1[2]f MB",
	"PAR2 needs %.1f GB, the budget is %.1f GB — that takes several passes over the source, and this run cannot reopen it": "PAR2 braucht %.1[1]f GB, das Budget sind %.1[2]f GB — das verlangt mehrere Durchläufe über die Quelle, und dieser Lauf kann sie nicht erneut öffnen",
	"close ZIP stream":    "ZIP-Strom abschließen",
	"data segments":       "Datensegmente",
	"PAR2 computation":    "PAR2-Berechnung",
	"close PAR2":          "PAR2 abschließen",
	"PAR2 stream":         "PAR2-Strom",
	"split PAR2":          "PAR2 aufteilen",
	"PAR2 segments":       "PAR2-Segmente",
	"connection %d":       "Verbindung %d",
	"yEnc for segment %d": "yEnc für Segment %d",
	"segment %d: server assigned %s instead of %s": "Segment %[1]d: Server vergab %[2]s statt %[3]s",
	"reconnect":                         "neu verbinden",
	"segment %d (%s) after %d attempts": "Segment %[1]d (%[2]s) nach %[3]d Versuchen",
	"data":                              "Daten",
	"a version 2 upload takes a folder and no source stream":     "ein Upload in Version 2 nimmt einen Ordner und keinen Quellstrom",
	"a version 1 upload takes a source stream and no folder":     "ein Upload in Version 1 nimmt einen Quellstrom und keinen Ordner",
	"only a version 2 upload of a folder has directory segments": "nur der Upload eines Ordners in Version 2 hat Verzeichnissegmente",

	// cmd/pumpwerk
	`pmpwrk %s — a media file or folder as an encrypted stream on Usenet

  pmpwrk serve  [-c pmpwrk.conf] [-tray|-no-tray] [-no-browser]
                                         queue, resume and API in one process
  pmpwrk upload [-c pmpwrk.conf] file.mkv|folder
                                         hands the file or folder to the service
  pmpwrk pause  [-c pmpwrk.conf]         holds every upload at its next article
  pmpwrk resume [-c pmpwrk.conf]         lets them go on
  pmpwrk check  <token>                  reports what's still on Usenet
  pmpwrk repost -file source <token>     reposts what's missing, from the source
  pmpwrk nzb    [-group G] [-o file.nzb] <token>
  pmpwrk info   <token>                  metrics and message IDs
  pmpwrk fetch  [-o file.zip] <token>    like a classic downloader
  pmpwrk cleanup                         removes what pmpwrk registered with the system
  pmpwrk version                         prints the version

Credentials come from US3_ACCESS (user:password) or
NNTP_USER/NNTP_PASS, set in the environment, e.g. by a secret manager.

Without -c, both use pmpwrk.conf in the user configuration directory; a
first serve writes it and the web interface sets up the rest.

upload, pause and resume need a running service (pmpwrk serve) — that's the only way
the number of connections to the server stays manageable. check, repost, nzb, info and
fetch work without one.
`: `pmpwrk %s — eine Mediendatei oder ein Ordner als verschlüsselter Strom im Usenet

  pmpwrk serve  [-c pmpwrk.conf] [-tray|-no-tray] [-no-browser]
                                         Warteschlange, Wiederaufnahme und API
  pmpwrk upload [-c pmpwrk.conf] datei.mkv|ordner
                                         übergibt die Datei oder den Ordner an den Dienst
  pmpwrk pause  [-c pmpwrk.conf]         hält jeden Upload am nächsten Artikel an
  pmpwrk resume [-c pmpwrk.conf]         lässt sie weiterlaufen
  pmpwrk check  <token>                  prüft, was noch im Usenet liegt
  pmpwrk repost -file quelle <token>     postet Fehlendes aus der Quelle nach
  pmpwrk nzb    [-group G] [-o datei.nzb] <token>
  pmpwrk info   <token>                  Kennzahlen und Message-IDs
  pmpwrk fetch  [-o datei.zip] <token>   wie ein klassischer Downloader
  pmpwrk cleanup                         entfernt, was pmpwrk im System angemeldet hat
  pmpwrk version                         gibt die Version aus

Zugangsdaten kommen aus US3_ACCESS (benutzer:passwort) oder
NNTP_USER/NNTP_PASS, gesetzt in der Umgebung, z. B. durch einen Secret-Manager.

Ohne -c nehmen beide pmpwrk.conf im Konfigurationsordner des Benutzers; ein
erstes serve schreibt sie, den Rest richtet die Weboberfläche ein.

upload, pause und resume brauchen einen laufenden Dienst (pmpwrk serve) — nur so
bleibt die Zahl der Verbindungen zum Server überschaubar. check, repost, nzb, info und fetch
kommen ohne aus.
`,
	"pmpwrk is paused; nothing goes to Usenet until it resumes.": "pmpwrk ist angehalten; bis zum Fortsetzen geht nichts ins Usenet.",
	"pmpwrk goes on.":                                "pmpwrk läuft weiter.",
	"\rpaused  %d/%d   ":                             "\rangehalten  %[1]d/%[2]d   ",
	"newsgroup":                                      "Newsgroup",
	"From header":                                    "From-Header",
	"concurrent connections":                         "gleichzeitige Verbindungen",
	"list each missing article individually":         "jeden fehlenden Artikel einzeln nennen",
	"\r%d/%d checked   ":                             "\r%[1]d/%[2]d geprüft   ",
	"checked      %d segments":                       "Geprüft      %d Segmente",
	"bodies       %d checked\n":                      "Inhalte      %d geprüft\n",
	"fetch every article's body instead of a sample": "jeden Artikelinhalt abrufen statt einer Stichprobe",
	"The server reports articles whose body is gone; every body was fetched.": "Der Server meldet Artikel, deren Inhalt fehlt; alle Inhalte wurden abgerufen.",
	" + %d PAR2 articles": " + %d PAR2-Artikel",
	// Identical in German: "in" is the same preposition in both languages.
	" in %s\n": " in %s\n",
	"repaired     %d articles are in a higher generation\n":                          "Repariert    %d Artikel liegen in einer höheren Generation\n",
	"copies       %d directory segments are readable in a single generation only.\n": "Kopien       %d Verzeichnissegmente sind nur in einer einzigen Generation lesbar.\n",
	"  segment %d: the second copy belongs under generation %d.\n":                   "  Segment %[1]d: Die zweite Kopie gehört unter Generation %[2]d.\n",
	"  segment %d: no generation is left for the second copy.\n":                     "  Segment %d: Für die zweite Kopie ist keine Generation mehr frei.\n",
	"  %s %d → gen %d\n":       "  %[1]s %[2]d → gen %[3]d\n",
	"state        complete":    "Zustand      vollständig",
	"missing      %d segments": "Fehlend      %d Segmente",
	", %d PAR2 articles":       ", %d PAR2-Artikel",
	"  segment %d (%s)\n":      "  Segment %[1]d (%[2]s)\n",
	"  PAR2 %d (%s)\n":         "  PAR2 %[1]d (%[2]s)\n",
	"PAR2         %d of %d recovery blocks left, %d data blocks affected\n": "PAR2         %[1]d von %[2]d Recovery-Blöcken übrig, %[3]d Datenblöcke betroffen\n",
	"             → repairable from PAR2":                                   "             → aus PAR2 wiederherstellbar",
	"             → NOT repairable from PAR2":                               "             → NICHT aus PAR2 wiederherstellbar",
	"\nWith the source file or folder at hand, this is enough:":             "\nMit der Quelldatei oder dem Quellordner zur Hand genügt:",
	"  pmpwrk repost -file <source> %s\n":                                   "  pmpwrk repost -file <quelle> %s\n",

	"output file (default: stdout)":         "Ausgabedatei (Vorgabe: stdout)",
	"poster attribute":                      "poster-Attribut",
	"don't write the password into the NZB": "das Passwort nicht ins NZB schreiben",
	"NZB written: %s\n":                     "NZB geschrieben: %s\n",
	"password for extraction: %s\n":         "Passwort für das Entpacken: %s\n",
	"the password is in the NZB — which makes it as confidential as the token itself.": "Das Passwort steht im NZB — es ist damit so vertraulich wie das Token selbst.",

	"the original source file or folder (required); without a job to compare names with, only its stream size is held against the token": "die ursprüngliche Quelldatei oder der ursprüngliche Quellordner (Pflicht); ohne Auftrag, mit dessen Namen sich vergleichen ließe, wird nur die Stromgröße gegen das Token geprüft",
	"only show what would be posted":                                        "nur zeigen, was gepostet würde",
	"-file is required: a repost is built from the source, not from PAR2":   "-file wird gebraucht: der Repost entsteht aus der Quelle, nicht aus PAR2",
	"the source is %d bytes, the token names %d — this isn't the same file": "die Quelle ist %[1]d Bytes groß, das Token nennt %[2]d — das ist nicht dieselbe Datei",
	"taking stock …":      "Bestandsaufnahme …",
	"nothing is missing.": "Es fehlt nichts.",
	"%d segments and %d PAR2 articles will be reposted one generation higher.\n":       "%[1]d Segmente und %[2]d PAR2-Artikel werden eine Generation höher neu gepostet.\n",
	"Segment %d is already in generation %d and cannot be reposted any higher.\n":      "Segment %[1]d steht schon in Generation %[2]d und kann nicht höher neu gepostet werden.\n",
	"PAR2 article %d is already in generation %d and cannot be reposted any higher.\n": "PAR2-Artikel %[1]d steht schon in Generation %[2]d und kann nicht höher neu gepostet werden.\n",
	"Every lost article is already in generation %d, so none can be reposted.":         "Jeder verlorene Artikel steht schon in Generation %d, daher kann keiner neu gepostet werden.",
	"PAR2 stays untouched and will not be recomputed.":                                 "PAR2 bleibt unberührt und wird nicht neu berechnet.",
	"  segment %d → %s\n": "  Segment %[1]d → %[2]s\n",
	"  PAR2 %d → %s\n":    "  PAR2 %[1]d → %[2]s\n",
	"\r%-5s %d/%d   ":     "\r%-5[1]s %[2]d/%[3]d   ",
	"%d segments and %d PAR2 articles reposted (%s)\n":                                            "%[1]d Segmente und %[2]d PAR2-Artikel nachgepostet (%[3]s)\n",
	"%s is a folder, but the token names a single file.":                                          "%s ist ein Ordner, das Token nennt aber eine einzelne Datei.",
	"%d directory segments are readable in a single generation only and get their second copy.\n": "%d Verzeichnissegmente sind nur in einer Generation lesbar und bekommen ihre zweite Kopie.\n",
	"%d directory segments copied into a further generation.\n":                                   "%d Verzeichnissegmente in eine weitere Generation kopiert.\n",

	"give exactly one file or folder": "genau eine Datei oder einen Ordner angeben",
	"nzblnk link: %s\n":               "nzblnk-Link: %s\n",

	// cmd/turbine
	`turbine %s — watch a US3 file from Usenet

  turbine [serve] [-tray|-no-tray] [-no-browser] [-web-port N]
                                         web interface and WebDAV share in one;
                                         on Linux also the folder, if set
  turbine stream [-addr localhost:8080] <token>
                                         one file over HTTP, with seeking
  turbine fetch  [-o file.zip] <token>   download the whole file
  turbine info   <token>                 metrics and message IDs
  turbine dav    [-addr localhost:8080]  the WebDAV share alone
  turbine mount  <folder>                the library as a folder (Linux)
  turbine login                          store the news server access
  turbine open   <nzblnk:…>              add a link to the library
  turbine register                       let turbine open nzblnk: links
  turbine cleanup                        remove what turbine registered with the system
  turbine version                        prints the version
  turbine help                           this text

The library is a file of nzblnk: links, one per line, in the user
configuration directory (us3/library); the web interface keeps it.

The news server access comes from the flags (-host, -port, -connections)
first, then from US3_ACCESS (user:password) or NNTP_USER/NNTP_PASS, then
from the access file turbine login writes.
`: `turbine %s — eine US3-Datei aus dem Usenet ansehen

  turbine [serve] [-tray|-no-tray] [-no-browser] [-web-port N]
                                         Weboberfläche und WebDAV-Freigabe in einem;
                                         unter Linux auch der Ordner, falls eingestellt
  turbine stream [-addr localhost:8080] <token>
                                         eine Datei über HTTP, mit Spulen
  turbine fetch  [-o datei.zip] <token>  die ganze Datei herunterladen
  turbine info   <token>                 Kennzahlen und Message-IDs
  turbine dav    [-addr localhost:8080]  nur die WebDAV-Freigabe
  turbine mount  <ordner>                die Bibliothek als Ordner (Linux)
  turbine login                          den Zugang zum Newsserver speichern
  turbine open   <nzblnk:…>              einen Link in die Bibliothek eintragen
  turbine register                       nzblnk:-Links mit turbine öffnen
  turbine cleanup                        entfernt, was turbine im System angemeldet hat
  turbine version                        gibt die Version aus
  turbine help                           dieser Text

Die Bibliothek ist eine Datei aus nzblnk:-Links, einer je Zeile, im
Konfigurationsverzeichnis des Nutzers (us3/library); die Weboberfläche
pflegt sie.

Der Zugang zum Newsserver kommt zuerst aus den Flags (-host, -port,
-connections), dann aus US3_ACCESS (benutzer:passwort) oder
NNTP_USER/NNTP_PASS, zuletzt aus der access-Datei, die turbine login schreibt.
`,
	"no news server is set":                                             "kein Newsserver eingestellt",
	"no news server set — run turbine login or give -host":              "kein Newsserver eingestellt — turbine login ausführen oder -host angeben",
	"port of the web interface (default: from the settings file, 8765)": "Port der Weboberfläche (Vorgabe: aus der Einstellungsdatei, 8765)",
	"settings file (default: in the user configuration directory)":      "Einstellungsdatei (Vorgabe: im Konfigurationsverzeichnis des Nutzers)",
	"do not open the browser on start, as for a start at login":         "beim Start keinen Browser öffnen, etwa beim Start mit der Anmeldung",
	"show the tray icon even when started from a terminal":              "das Tray-Symbol auch beim Start aus einem Terminal zeigen",
	"show no tray icon":                   "kein Tray-Symbol zeigen",
	"turbine is already running at %s.\n": "turbine läuft schon unter %s.\n",
	"settings file: %v":                   "Einstellungsdatei: %v",
	"Port %d is taken by another program. Choose another one with -web-port or with Port in %s.": "Port %d ist von einem anderen Programm belegt. Wähle einen anderen mit -web-port oder mit Port in %s.",
	"turbine at %s — WebDAV at %sdav/\n":                                                         "turbine unter %[1]s — WebDAV unter %[2]sdav/\n",
	"address for the HTTP server":                                                                "Adresse für den HTTP-Server",
	"%s — %s, %d bytes, %d segments\n":                                                           "%[1]s — %[2]s, %[3]d Bytes, %[4]d Segmente\n",
	"%s lists the folder (%d bytes, %d segments).":                                               "%[1]s zeigt den Ordner (%[2]d Bytes, %[3]d Segmente).",
	"%s plays its media file.":                                                                   "%s spielt seine Mediendatei ab.",
	"The folder cannot be opened: an article of its directory is missing in every generation. It opens again once the upload is repaired.": "Der Ordner lässt sich nicht öffnen: Ein Artikel seines Verzeichnisses fehlt in allen Generationen. Er lässt sich wieder öffnen, sobald der Upload repariert ist.",
	"The folder cannot be opened: its directory is damaged, or the token belongs to another upload.":                                       "Der Ordner lässt sich nicht öffnen: Sein Verzeichnis ist beschädigt, oder das Token gehört zu einem anderen Upload.",
	"The folder cannot be opened, because its directory could not be fetched: %v":                                                          "Der Ordner lässt sich nicht öffnen, weil sein Verzeichnis nicht geholt werden konnte: %v",

	// cmd/turbine (dav, login)
	"address for the WebDAV server":                               "Adresse für den WebDAV-Server",
	"library file (default: in the user configuration directory)": "Bibliotheksdatei (Vorgabe: im Konfigurationsverzeichnis des Nutzers)",
	"access file (default: in the user configuration directory)":  "access-Datei (Vorgabe: im Konfigurationsverzeichnis des Nutzers)",
	"news server to read from":                                    "Newsserver, von dem gelesen wird",
	"connections to the news server":                              "Verbindungen zum Newsserver",
	"user:password the WebDAV clients must send":                  "benutzer:passwort, den WebDAV-Clients mitschicken müssen",
	"access file: %v":                                             "access-Datei: %v",
	"%s can be reached from the network — set -auth user:password or Auth in the access file": "%s ist aus dem Netz erreichbar — -auth benutzer:passwort oder Auth in der access-Datei setzen",
	"no news server credentials — run turbine login":                                          "keine Zugangsdaten für den Newsserver — turbine login ausführen",
	"WebDAV on %s — library %s\n":                                                             "WebDAV auf %[1]s — Bibliothek %[2]s\n",
	"saved to %s\n":                                                                           "gespeichert in %s\n",
	"News server":                                                                             "Newsserver",
	"Port":                                                                                    "Port",
	"User":                                                                                    "Benutzer",
	"Password (empty keeps the current one): ":                                                "Passwort (leer behält das bisherige): ",
	"port %q is not a number":                                                                 "Port %q ist keine Zahl",
	"(input is visible) ":                                                                     "(Eingabe ist sichtbar) ",
	"connections must be at least 1, not %d":                                                  "Verbindungen müssen mindestens 1 sein, nicht %d",
	"-auth and Auth in the access file must be user:password, with neither part empty":                                           "-auth und Auth in der access-Datei müssen benutzer:passwort sein, keiner der beiden Teile leer",
	"Give exactly one folder to mount the library on.":                                                                           "Genau einen Ordner angeben, in den die Bibliothek eingehängt wird.",
	"Mounting library %s on %s.\n":                                                                                               "Hänge Bibliothek %[1]s in %[2]s ein.\n",
	"turbine mount needs FUSE, which only Linux offers here. Serve the library with turbine dav and mount it with rclone mount.": "turbine mount braucht FUSE, und das gibt es hier nur unter Linux. Die Bibliothek mit turbine dav freigeben und mit rclone mount einhängen.",

	// cmd/turbine: open, register, cleanup
	"Could not remove the start at login entry: %v":                               "Der Eintrag für den Start bei der Anmeldung konnte nicht entfernt werden: %v",
	"Could not remove the Start menu entry: %v":                                   "Der Startmenü-Eintrag konnte nicht entfernt werden: %v",
	"%s could not be added to the library: %v":                                    "%s konnte nicht in die Bibliothek eingetragen werden: %v",
	"%s is already in the library.":                                               "%s steht schon in der Bibliothek.",
	"%s is in the library now.":                                                   "%s steht jetzt in der Bibliothek.",
	"The handler before turbine could not be read: %v":                            "Der Handler vor turbine ließ sich nicht lesen: %v",
	"This is a classic nzblnk: link, and no program opened those before turbine.": "Das ist ein klassischer nzblnk:-Link, und vor turbine hat kein Programm solche Links geöffnet.",
	"The link could not be passed on to %s: %v":                                   "Der Link ließ sich nicht an %s weiterreichen: %v",
	"%s names turbine itself as the program before turbine, so classic nzblnk: links cannot be passed on. Correct or remove the file.": "%s nennt turbine selbst als das Programm vor turbine, klassische nzblnk:-Links lassen sich deshalb nicht weiterreichen. Bitte die Datei berichtigen oder löschen.",
	"turbine cannot use this link: %v":                                                   "Mit diesem Link kann turbine nichts anfangen: %v",
	"The notification could not be shown: %v":                                            "Die Benachrichtigung ließ sich nicht anzeigen: %v",
	"library file turbine open writes to (default: in the user configuration directory)": "Bibliotheksdatei, in die turbine open schreibt (Vorgabe: im Konfigurationsverzeichnis des Nutzers)",
	"This system has no desktop to register with. Add links to %s by hand.":              "Dieses System hat keinen Desktop, bei dem sich turbine anmelden könnte. Links bitte von Hand in %s eintragen.",
	"turbine now opens nzblnk: links.":                                                   "turbine öffnet jetzt nzblnk:-Links.",
	"No program opened classic nzblnk: links before, so they have nowhere to go.":        "Vorher hat kein Programm klassische nzblnk:-Links geöffnet, sie gehen deshalb nirgendwohin.",
	"Classic nzblnk: links go on to %s.":                                                 "Klassische nzblnk:-Links gehen weiter an %s.",
	"Run turbine register from the built binary, not through go run.":                    "turbine register bitte aus dem gebauten Binary starten, nicht über go run.",

	// internal/turbine/mount
	"%s must be an existing, empty folder (%v).":    "%[1]s muss ein vorhandener, leerer Ordner sein (%[2]v).",
	"%s must be empty to mount the library on it.":  "%s muss leer sein, damit die Bibliothek darin eingehängt werden kann.",
	"Releasing %s failed: %v (%s).":                 "%[1]s ließ sich nicht lösen: %[2]v (%[3]s).",
	"Neither fusermount3 nor fusermount was found.": "Weder fusermount3 noch fusermount wurde gefunden.",
	"Mounting %s failed: %v.":                       "%[1]s ließ sich nicht einhängen: %[2]v.",

	// cmd/us3probe
	"NNTP host (or $NNTP_HOST)":           "NNTP-Host (oder $NNTP_HOST)",
	"port (or $NNTP_PORT)":                "Port (oder $NNTP_PORT)",
	"newsgroup, e.g. alt.test (required)": "Newsgroup, z. B. alt.test (Pflicht)",
	`From header, e.g. "Test <test@example.invalid>" (required with -post)`: `From-Header, z. B. "Test <test@example.invalid>" (Pflicht bei -post)`,
	"unencrypted instead of TLS":                                         "unverschlüsselt statt TLS",
	"certificate name, when -host is an IP":                              "Zertifikatsname, wenn -host eine IP ist",
	"actually post — otherwise just a connection test":                   "wirklich posten — sonst nur Verbindungstest",
	"show protocol traffic":                                              "Protokollverkehr zeigen",
	"wait time between posting and fetching":                             "Wartezeit zwischen Posten und Abruf",
	"check only the read side: fetch by message ID alone":                "nur die Leseseite prüfen: Abruf allein per Message-ID",
	"host for fetching, if different from -host (e.g. news.example.net)": "Host für den Abruf, falls anders als -host (z. B. news.example.net)",
	"fetch attempts, until the article has propagated":                   "Abrufversuche, bis der Artikel propagiert ist",
	"-host (or $NNTP_HOST) and -group are required.":                     "-host (oder $NNTP_HOST) und -group sind Pflicht.",
	"read probe against %s:%d, group %s\n\n":                             "Leseprobe gegen %[1]s:%[2]d, Gruppe %[3]s\n\n",
	"the read side holds up: fetching by message ID alone works.\nThe write side is therefore NOT checked — that needs -post.": "Die Leseseite trägt: Abruf allein über die Message-ID funktioniert.\nDie Schreibseite ist damit NICHT geprüft — dafür braucht es -post.",
	"token        %s\n":                        "Token        %s\n",
	"message ID   %s\n":                        "Message-ID   %s\n",
	"target       %s:%d, group %s, TLS=%v\n\n": "Ziel         %[1]s:%[2]d, Gruppe %[3]s, TLS=%[4]v\n\n",
	"random: %v":                               "Zufall: %v",
	"-from is required when posting":           "-from ist beim Posten Pflicht",
	"login: %v":                                "Anmeldung: %v",
	"login ok (user %s)\n":                     "Anmeldung ok (Benutzer %s)\n",
	// Identical in German: MODE READER is an NNTP command, not a phrase to
	// translate, and this reports it verbatim.
	"MODE READER: %v\n":                 "MODE READER: %v\n",
	"MODE READER: %d %s\n":              "MODE READER: %d %s\n",
	"capabilities: %s\n":                "Capabilities: %s\n",
	"capabilities afterward: %s\n":      "Capabilities danach: %s\n",
	"posting according to server: %v\n": "Posting laut Server: %v\n",
	"GROUP %s: %d %s %v":                "GROUP %[1]s: %[2]d %[3]s %[4]v",
	"\ndry run — nothing will be posted. The article would be:":            "\nTrockenlauf — es wird nichts gepostet. Der Artikel wäre:",
	"\nTo actually post: add -post and -from.":                             "\nZum tatsächlichen Posten: -post und -from ergänzen.",
	"Warning: a posted article propagates to foreign peers":                "Achtung: Ein geposteter Artikel propagiert an fremde Peers",
	"and is practically impossible to retract.":                            "und lässt sich praktisch nicht zurückholen.",
	"post with our own message ID":                                         "Posten mit eigener Message-ID",
	"accepted; server names no ID in the 240 response (then ours applies)": "angenommen; Server nennt in der 240-Antwort keine ID (dann gilt unsere)",
	"accepted, server confirms %s":                                         "angenommen, Server bestätigt %s",
	"server REPLACED the ID: sent %s, got back %s":                         "Server ERSETZTE die ID: gesendet %[1]s, zurück %[2]s",
	"\nfetching against %s …\n":                                            "\nAbruf gegen %s …\n",
	"read connection: %v":                                                  "Leseverbindung: %v",
	"login on the read server: %v":                                         "Anmeldung am Leseserver: %v",
	"STAT on our own ID":                                                   "STAT auf die eigene ID",
	"STAT on our own ID (%s)":                                              "STAT auf die eigene ID (%s)",
	"%s after %s":                                                          "%[1]s nach %[2]s",
	"ARTICLE on our own ID":                                                "ARTICLE auf die eigene ID",
	"message ID in the fetched article":                                    "Message-ID im abgerufenen Artikel",
	"payload unchanged":                                                    "Nutzdaten unverändert",
	"%d body lines, checksum %s":                                           "%[1]d Body-Zeilen, Prüfsumme %[2]s",
	"matches":                                                              "stimmt",
	"differs":                                                              "weicht ab",
	"second post under the same ID":                                        "Zweiter Post unter derselben ID",
	"rejected — %v":                                                        "abgelehnt — %v",
	"was accepted; the generation logic from §6 doesn't apply here as expected": "wurde angenommen; die Generationen-Logik aus §6 greift hier nicht wie gedacht",
	"a never-posted ID stays unknown":                                           "Nie gepostete ID bleibt unbekannt",
	"STAT on %s":                                                                "STAT auf %s",
	"deterministic message IDs work with this provider.":                        "Deterministische Message-IDs funktionieren bei diesem Provider.",
	"\n─── Result ───":                                                          "\n─── Ergebnis ───",
	"FAIL ":                                                                     "FEHLT",
	// Identical in German: kept alongside "FAIL " so a translator sees both
	// halves of the pass/fail pair, though this one stays untranslated.
	"  ok ": "  ok ",
	"at least one assumption doesn't hold — see above.": "Mindestens eine Annahme trägt nicht — siehe oben.",

	"connection":                      "Verbindung",
	"GROUP response readable":         "GROUP-Antwort lesbar",
	"none found":                      "keine gefunden",
	"get a message ID from the group": "Message-ID aus der Gruppe holen",
	"second connection":               "Zweite Verbindung",
	"STAT without a prior GROUP":      "STAT ohne vorheriges GROUP",
	// Identical in German: reports the raw NNTP command and status code.
	"STAT %s → 430":                  "STAT %s → 430",
	"%s (%s)":                        "%[1]s (%[2]s)",
	"ARTICLE without a prior GROUP":  "ARTICLE ohne vorheriges GROUP",
	"%d header, %d body lines in %s": "%[1]d Header-, %[2]d Body-Zeilen in %[3]s",
	"returned ID matches":            "Zurückgelieferte ID stimmt überein",
	"unknown ID cleanly rejected":    "Unbekannte ID sauber abgewiesen",

	// internal/pumpwerk/config
	// The four directory labels are the key names from pmpwrk.conf itself —
	// translating them would name a key that doesn't exist in the file.
	"File       %s\n": "Datei      %s\n",
	"MainDir    %s\n": "MainDir    %s\n",
	"InDir      %s\n": "InDir      %s\n",
	"DoneDir    %s\n": "DoneDir    %s\n",
	"StateDir   %s\n": "StateDir   %s\n",
	"User       %s\n": "Benutzer   %s\n",
	"Password   %s\n": "Passwort   %s\n",
	"Server     %s (post) / %s (read), port %d, %d connections\n":    "Server     %[1]s (Posten) / %[2]s (Lesen), Port %[3]d, %[4]d Verbindungen\n",
	"Second     %s, port %d, %d connections, user %s, password %s\n": "Second     %[1]s, Port %[2]d, %[3]d Verbindungen, Benutzer %[4]s, Passwort %[5]s\n",
	"Upload     %s, %d KiB, %d %% PAR2\n":                            "Upload     %[1]s, %[2]d KiB, %[3]d %% PAR2\n",
	"API        %s, token %s\n":                                      "API        %[1]s, Token %[2]s\n",
	"Scripts    pre=%s post=%s\n":                                    "Skripte    pre=%[1]s post=%[2]s\n",
	"Scripts    pre=%s post=%s notice=%s\n":                          "Skripte    pre=%[1]s post=%[2]s notice=%[3]s\n",
	"(set)":                                                          "(gesetzt)",
	"(empty)":                                                        "(leer)",
	"configuration":                                                  "Konfiguration",
	"%s is %#o — whoever can read it can post and see every token; 0600 is recommended": "%s ist %#o — wer sie lesen kann, kann posten und sieht jedes Token; empfohlen ist 0600",
	"%s:%d: not an assignment (expected Key = value)":                                   "%s:%d: keine Zuweisung (erwartet: Schlüssel = Wert)",
	"%s needs a number, not %q":                                                         "%s braucht eine Zahl, nicht %q",
	"%s wants auto or manual, not %q":                                                   "%s erwartet auto oder manual, nicht %q",
	"%s wants en, de or nothing, not %q":                                                "%s erwartet en, de oder nichts, nicht %q",
	"unknown key %q":                                                                    "unbekannter Schlüssel %q",

	// internal/pumpwerk/state
	"negative sizes: %d/%d": "negative Größen: %[1]d/%[2]d",
	"%s is %d bytes, expected %d — that's another job's bitmap": "%[1]s hat %[2]d Bytes, erwartet %[3]d — das ist die Bitmap eines anderen Auftrags",
	"%s doesn't carry the expected magic":                       "%s trägt nicht die erwartete Kennung",
	"%s names %d segments, expected %d":                         "%[1]s nennt %[2]d Segmente, erwartet %[3]d",
	"%s names %d PAR2 articles, expected %d":                    "%[1]s nennt %[2]d PAR2-Artikel, erwartet %[3]d",
	"unknown kind %v":                                           "unbekannte Art %v",
	"%v %d is outside 0..%d":                                    "%[1]v %[2]d liegt außerhalb 0..%[3]d",

	"state directory":     "Zustandsverzeichnis",
	"invalid job ID %q":   "ungültige Auftrags-ID %q",
	"job %s":              "Auftrag %s",
	"job %s is corrupted": "Auftrag %s ist beschädigt",

	// internal/pumpwerk/daemon, version 2
	"The source %s now holds %d bytes, but the job names %d; it is no longer the same source.":               "Die Quelle %[1]s umfasst jetzt %[2]d Bytes, der Auftrag nennt %[3]d; es ist nicht mehr dieselbe Quelle.",
	"The source %s now makes a stream of %d bytes, but the token names %d; it is no longer the same source.": "Die Quelle %[1]s ergibt jetzt einen Strom von %[2]d Bytes, das Token nennt %[3]d; es ist nicht mehr dieselbe Quelle.",
	"%s is still being transferred, so its folder cannot be uploaded yet.":                                   "%s wird noch übertragen; der Ordner lässt sich deshalb noch nicht hochladen.",
	"There is no read connection to copy the directory segments from.":                                       "Es gibt keine Leseverbindung, über die sich die Verzeichnissegmente kopieren ließen.",

	// internal/pumpwerk/daemon
	"The pause holds, but it could not be saved; a restart would forget it":                     "Die Pause gilt, ließ sich aber nicht speichern; ein Neustart würde sie vergessen",
	"The upload goes on, but the saved pause could not be removed; a restart would pause again": "Der Upload läuft weiter, aber die gespeicherte Pause ließ sich nicht entfernen; ein Neustart hielte wieder an",
	"source":           "Quelle",
	"progress":         "Fortschritt",
	"token":            "Token",
	"saving the token": "Token sichern",
	"%s is not a file of the source directory.":                 "%s ist keine Datei des Quellverzeichnisses.",
	"%s cannot be added now.":                                   "%s lässt sich jetzt nicht hinzufügen.",
	"%s leads out of the source directory.":                     "%s führt aus dem Quellverzeichnis hinaus.",
	"%s cannot be added by hand while the source is automatic.": "%s lässt sich nicht von Hand hinzufügen, solange die Quelle automatisch ist.",
	"%s is empty":                                             "%s ist leer",
	"job %s is already queued":                                "Auftrag %s ist schon eingereiht",
	"Job %s is no longer waiting.":                            "Auftrag %s wartet nicht mehr.",
	"Job %s is uploaded; there is nothing to retry.":          "Auftrag %s ist hochgeladen; es gibt nichts zu wiederholen.",
	"Job %s was turned down; retrying would not change that.": "Auftrag %s wurde abgelehnt; ein neuer Versuch änderte daran nichts.",
	"job %s is not running and not pending":                   "Auftrag %s läuft nicht und wartet nicht",
	"job %s is not pending":                                   "Auftrag %s wartet nicht",
	"the source is now %d bytes, the job names %d — that's no longer the same file": "die Quelle hat jetzt %[1]d Bytes, der Auftrag nennt %[2]d — das ist nicht mehr dieselbe Datei",

	// internal/pumpwerk/api
	"not authorized":           "nicht berechtigt",
	"source is missing":        "Quelle fehlt",
	"request not readable: %v": "Anfrage nicht lesbar: %v",

	// cmd/pumpwerk/serve.go
	"resume: %v": "Wiederaufnahme: %v",
	"Api.Token is empty — the interface controls uploads and hands out tokens the password can be derived from": "Api.Token ist leer — die Schnittstelle steuert Uploads und gibt Tokens heraus, aus denen das Passwort ableitbar ist",
	"StateDir is missing — without a state directory no job survives a restart":                                 "StateDir fehlt — ohne Zustandsverzeichnis überlebt kein Auftrag einen Neustart",
	"no server user set — posting will fail until the settings page or pmpwrk.conf names one":                   "kein Server-Benutzer gesetzt — Posten schlägt fehl, bis die Einstellungsseite oder pmpwrk.conf einen nennt",
	"configuration file (default: pmpwrk.conf in the user configuration directory)":                             "Konfigurationsdatei (Standard: pmpwrk.conf im Konfigurationsordner des Benutzers)",
	"configuration: %v": "Konfiguration: %v",
	"Wrote a first %s; the web interface sets up the rest.":          "Eine erste %s ist geschrieben; den Rest richtet die Weboberfläche ein.",
	"pmpwrk is already running at %s.\n":                             "pmpwrk läuft schon unter %s.\n",
	"%s is taken by another program. Choose another Api.Bind in %s.": "%[1]s ist von einem anderen Programm belegt. Wähle in %[2]s ein anderes Api.Bind.",
	"pmpwrk cannot listen on %s (%v). Check Api.Bind in %s.":         "pmpwrk kann nicht auf %[1]s lauschen (%[2]v). Prüfe Api.Bind in %[3]s.",
	"pmpwrk at %s\n": "pmpwrk unter %s\n",
	"The interface is open to the network; set a password on the settings page.": "Die Oberfläche ist im Netz offen; setze auf der Einstellungsseite ein Passwort.",

	// internal/pumpwerk/api (web.go) — the WebUI. Its labels are single
	// words by design: they head table columns, they are never joined into
	// sentences.

	// internal/pumpwerk/api (client.go)
	"no service reachable at %s — is `pmpwrk serve` running?": "unter %s ist kein Dienst erreichbar — läuft `pmpwrk serve`?",
	// Identical in German: carries the server's own message and its status code.
	"%s (%d)":             "%[1]s (%[2]d)",
	"%s answered with %d": "%[1]s antwortet mit %[2]d",

	// cmd/pumpwerk/upload.go
	"configuration file (for address and token; default: pmpwrk.conf in the user configuration directory)": "Konfigurationsdatei (für Adresse und Token; Standard: pmpwrk.conf im Konfigurationsordner des Benutzers)",
	"wait for the end and show progress":                                "auf das Ende warten und den Fortschritt zeigen",
	"job %s enqueued\n":                                                 "Auftrag %s eingereiht\n",
	"token of the started upload: %s\n":                                 "Token des begonnenen Uploads: %s\n",
	"Api.Token is missing in %s":                                        "Api.Token fehlt in %s",
	"%v — without the configuration neither address nor token is known": "%v — ohne die Konfiguration sind weder Adresse noch Token bekannt",
	"\rdone: %d segments, %d PAR2 articles%s\n":                         "\rfertig: %[1]d Segmente, %[2]d PAR2-Artikel%[3]s\n",
	"\r%s  %d/%d (%d %%)   ":                                            "\r%[1]s  %[2]d/%[3]d (%[4]d %%)   ",
	// Identical in German: the status word comes from the API as it stands.
	"\r%s …   ": "\r%s …   ",

	// internal/pumpwerk/watch
	"copied to %s, but couldn't remove %s": "nach %[1]s kopiert, aber %[2]s ließ sich nicht entfernen",
	"no free name for %s in %s":            "kein freier Name für %[1]s in %[2]s",
	"%s is neither a file, a folder nor a link and cannot be copied to another volume.": "%s ist weder Datei noch Ordner noch Verknüpfung und lässt sich nicht auf ein anderes Volume kopieren.",

	// internal/pumpwerk/script
	"script %s":                    "Skript %s",
	"script %s ended with code %d": "Skript %[1]s endete mit Code %[2]d",
	"script %s ran longer than %s and was terminated": "Skript %[1]s lief länger als %[2]s und wurde beendet",

	// internal/pumpwerk/daemon (aftercare.go)
	"job %s has no token":                        "Auftrag %s hat kein Token",
	"nothing is missing":                         "es fehlt nichts",
	"the source %s is gone or has changed":       "die Quelle %s ist weg oder hat sich geändert",
	"the last repost was less than 24 hours ago": "der letzte Repost ist keine 24 Stunden her",

	// internal/turbine/library
	"link carries no US3 token":                         "Link trägt kein US3-Token",
	"link carries no US3 token: %v":                     "Link trägt kein US3-Token: %v",
	"not an nzblnk: link":                               "kein nzblnk:-Link",
	"link has no title":                                 "Link hat keinen Titel",
	"line %d: %v":                                       "Zeile %d: %v",
	"%s is already taken by line %d":                    "%[1]s ist schon durch Zeile %[2]d belegt",
	"%s clashes with a file or folder of the same name": "%s kollidiert mit einer gleichnamigen Datei oder einem Ordner",
	"expected Key = Value":                              "erwartet Schlüssel = Wert",
	"%s wants a positive number, got %q":                "%s erwartet eine positive Zahl, bekam %q",
	"%s wants yes or no, got %q":                        "%s verlangt yes oder no, nicht %q",
	"There is no free place for %s in the library.":     "In der Bibliothek ist kein Platz mehr frei für %s.",

	// internal/turbine/settings
	"%s wants en or de, got %q": "%s verlangt en oder de, nicht %q",

	// internal/turbine/handler
	"The system still opens %s: links with %s.":                                 "Das System öffnet %[1]s:-Links weiter mit %[2]s.",
	"The system did not take turbine as the handler for %s: links.":             "Das System hat turbine nicht als Handler für %s:-Links übernommen.",
	"LaunchServices refused the handler with status %s.":                        "LaunchServices hat den Handler mit Status %s abgelehnt.",
	"The handler %s has no Exec line turbine could find.":                       "Für den Handler %s hat turbine keine Exec-Zeile gefunden.",
	"turbine is no longer where it was registered. Run turbine register again.": "turbine liegt nicht mehr dort, wo es angemeldet wurde. Bitte turbine register erneut ausführen.",

	// internal/turbine/pool
	"connection pool is closed": "Verbindungspool ist geschlossen",

	// internal/turbine/web
	// "Status" is identical in German; the entry stays so
	// TestCallSiteKeysAreCataloged does not flag it as missing.
	"Library":  "Bibliothek",
	"Status":   "Status",
	"Settings": "Einstellungen",
	"No password — reachable by anyone on the network": "Kein Passwort — für jeden im Netz erreichbar",
	"No password — reachable from this computer only":  "Kein Passwort — nur von diesem Computer aus erreichbar",
	"Unprotected":         "Ungeschützt",
	"There is a warning.": "Es gibt eine Warnung.",

	"Paste a link":                  "Link einfügen",
	"What would you like to watch?": "Was möchtest du schauen?",
	"File as":                       "Ablegen als",
	"Link recognised":               "Link erkannt",
	"1 title · %s":                  "1 Titel · %s",
	"%d titles · %s":                "%d Titel · %s",
	"For VLC, IINA or Plex":         "Für VLC, IINA oder Plex",
	"To pass on":                    "Zum Weitergeben",
	"It comes from the link. A slash files it into a folder, as in Movies/Tears of Steel.": "Er kommt aus dem Link. Ein Schrägstrich legt ihn in einen Ordner, etwa Movies/Tears of Steel.",
	"Add":          "Hinzufügen",
	"Rename":       "Umbenennen",
	"Remove":       "Entfernen",
	"New title":    "Neuer Titel",
	"Save":         "Speichern",
	"Cancel":       "Abbrechen",
	"Open turbine": "turbine öffnen",
	"Open pmpwrk":  "pmpwrk öffnen",
	"Quit":         "Beenden",
	"The library is empty. Paste a link above to add the first film.":               "Die Bibliothek ist leer. Füge oben einen Link ein, um den ersten Film hinzuzufügen.",
	"Media servers show new titles after their next library scan.":                  "Mediaserver zeigen neue Titel nach ihrem nächsten Scan der Mediathek.",
	"Remove %s from the library? The film stays on Usenet; its link adds it again.": "%s aus der Bibliothek entfernen? Der Film bleibt im Usenet; sein Link fügt ihn wieder hinzu.",
	"%s is in the library.": "%s ist in der Bibliothek.",
	"There is already a film under this name; this one is now called %s and can be renamed.": "Unter diesem Namen gibt es schon einen Film; dieser heißt jetzt %s und lässt sich umbenennen.",
	"This film is already in the library, as %s.":                                            "Dieser Film ist schon in der Bibliothek, als %s.",
	"Renamed to %s.":                                                     "Umbenannt in %s.",
	"%s was removed from the library.":                                   "%s wurde aus der Bibliothek entfernt.",
	"This is not a US3 link.":                                            "Das ist kein US3-Link.",
	"This link cannot be read. Copy it again, whole.":                    "Dieser Link ist nicht lesbar. Kopiere ihn noch einmal, vollständig.",
	"The title is empty. Give the film a name.":                          "Der Titel ist leer. Gib dem Film einen Namen.",
	"The library could not be saved: no permission to write.":            "Die Bibliothek konnte nicht gespeichert werden: keine Schreibrechte.",
	"The library could not be saved: the disk is full.":                  "Die Bibliothek konnte nicht gespeichert werden: Die Platte ist voll.",
	"The library could not be saved: %v.":                                "Die Bibliothek konnte nicht gespeichert werden: %v.",
	"This entry is no longer in the library.":                            "Dieser Eintrag ist nicht mehr in der Bibliothek.",
	"This entry has changed in the meantime. Look at the library again.": "Dieser Eintrag hat sich inzwischen geändert. Sieh dir die Bibliothek noch einmal an.",
	"There is already a film under this name.":                           "Unter diesem Namen gibt es schon einen Film.",
	"The library file keeps changing. Try again in a moment.":            "Die Bibliotheksdatei ändert sich ständig. Versuch es gleich noch einmal.",

	// internal/turbine/web (answers.go, settings.go)
	"Connected. The server accepts user name and password.":                                           "Verbunden. Der Server nimmt Benutzername und Passwort an.",
	"User name or password wrong.":                                                                    "Benutzername oder Passwort falsch.",
	"The server does not allow that many connections. Set fewer.":                                     "Der Server erlaubt nicht so viele Verbindungen. Stelle weniger ein.",
	"The server cannot be reached. Check its name and port.":                                          "Der Server ist nicht erreichbar. Prüfe Name und Port.",
	"The server does not speak SSL on this port. Switch SSL off or choose its SSL port, usually 563.": "Der Server spricht auf diesem Port kein SSL. Schalte SSL ab oder wähle seinen SSL-Port, meist 563.",
	"The server answered: %v":                                                                         "Der Server antwortete: %v",
	"Saved. New connections use the new settings.":                                                    "Gespeichert. Neue Verbindungen nutzen die neuen Einstellungen.",
	"Saved. The new port takes effect after a restart.":                                               "Gespeichert. Der neue Port gilt nach einem Neustart.",
	"Saved.": "Gespeichert.",
	"Enter the server's name and a port between 1 and 65535.":                                                    "Gib den Namen des Servers und einen Port zwischen 1 und 65535 ein.",
	"Connections must be a number from 1 to 100.":                                                                "Verbindungen müssen eine Zahl von 1 bis 100 sein.",
	"Enter the password again when you change the server, the user or turn SSL off.":                             "Gib das Passwort noch einmal ein, wenn du den Server oder den Benutzer änderst oder SSL abschaltest.",
	"The settings could not be saved: %v.":                                                                       "Die Einstellungen konnten nicht gespeichert werden: %v.",
	"The port must be a number from 1 to 65535.":                                                                 "Der Port muss eine Zahl von 1 bis 65535 sein.",
	"The folder %s does not exist or cannot be read.":                                                            "Den Ordner %s gibt es nicht, oder er ist nicht lesbar.",
	"The folder %s is not empty. The library needs an empty folder.":                                             "Der Ordner %s ist nicht leer. Die Bibliothek braucht einen leeren Ordner.",
	"A field contains a line break or another control character. Remove it.":                                     "Ein Feld enthält einen Zeilenumbruch oder ein anderes Steuerzeichen. Entferne es.",
	"This does not look like a news server.":                                                                     "Das sieht nicht nach einem Newsserver aus.",
	"Open turbine by this machine's address or its name in the home network, or set a password in the settings.": "Öffne turbine über die Adresse dieses Rechners oder seinen Namen im Heimnetz, oder setze in den Einstellungen ein Passwort.",
	"The login in use is not the saved one. Enter the password to save it.":                                      "Die verwendete Anmeldung ist nicht die gespeicherte. Gib das Passwort ein, um sie zu speichern.",
	"Server":      "Server",
	"SSL":         "SSL",
	"User name":   "Benutzername",
	"Password":    "Passwort",
	"unchanged":   "unverändert",
	"Connections": "Verbindungen",
	"As many as your account allows at once; turbine uses no more.": "So viele, wie dein Zugang gleichzeitig erlaubt; turbine nutzt nicht mehr.",
	"Test connection":               "Verbindung testen",
	"Shares":                        "Freigaben",
	"Port of this interface":        "Port dieser Oberfläche",
	"Takes effect after a restart.": "Gilt nach einem Neustart.",
	"This run uses port %d.":        "Dieser Lauf nutzt Port %d.",
	"Mount folder":                  "Mount-Ordner",
	"An existing, empty folder. Leave it empty for no mount.": "Ein vorhandener, leerer Ordner. Leer lassen für keinen Mount.",
	"Share the library over WebDAV":                           "Die Bibliothek über WebDAV freigeben",
	"Playback on this device":                                 "Wiedergabe auf diesem Gerät",
	"Playlist (VLC & others)":                                 "Playlist (VLC & andere)",
	"Browser":                                                 "Browser",
	"Applies only to this browser on this device.":            "Gilt nur für diesen Browser auf diesem Gerät.",
	"IINA must be installed. A browser cannot tell whether it is; without it, pressing play does nothing.":       "IINA muss installiert sein. Ein Browser kann das nicht prüfen; ohne IINA passiert beim Abspielen nichts.",
	"Choosing a player needs JavaScript. Without it, play downloads a playlist that VLC and other players open.": "Die Wahl des Players braucht JavaScript. Ohne JavaScript lädt „Abspielen“ eine Playlist, die VLC und andere Player öffnen.",
	"Language":            "Sprache",
	"As the browser says": "Wie der Browser sagt",

	// internal/turbine/web (auth.go)
	"Wrong password.": "Falsches Passwort.",
	"Log in":          "Anmelden",
	"Log out":         "Abmelden",
	"Protection":      "Schutz",
	"A password protects the interface and WebDAV. WebDAV takes it with any user name.":                  "Ein Passwort schützt die Oberfläche und WebDAV. WebDAV nimmt es mit jedem Benutzernamen an.",
	"Without a password anyone on the network can see the library, add links and change these settings.": "Ohne Passwort kann jeder im Netz die Bibliothek sehen, Links hinzufügen und diese Einstellungen ändern.",
	"Current password":               "Aktuelles Passwort",
	"New password":                   "Neues Passwort",
	"New password again":             "Neues Passwort noch einmal",
	"Change password":                "Passwort ändern",
	"Set password":                   "Passwort setzen",
	"Remove password":                "Passwort entfernen",
	"The current password is wrong.": "Das aktuelle Passwort ist falsch.",
	"Enter a new password.":          "Gib ein neues Passwort ein.",
	"The two new passwords differ.":  "Die beiden neuen Passwörter unterscheiden sich.",
	"The password is set. The interface and WebDAV ask for it from now on.":         "Das Passwort ist gesetzt. Oberfläche und WebDAV fragen ab jetzt danach.",
	"The password is removed. Anyone on the network can reach the interface again.": "Das Passwort ist entfernt. Jeder im Netz erreicht die Oberfläche wieder.",

	"This computer": "Dieser Computer",
	"Version %s":    "Version %s",
	"Show %s in the menu bar or the notification area":                                 "%s in der Menüleiste oder im Infobereich zeigen",
	"Without the icon, quit %s with the button below. A second start opens this page.": "Ohne das Symbol beendest du %s mit dem Knopf unten. Ein zweiter Start öffnet diese Seite.",
	"Quit %s":                           "%s beenden",
	"%s has quit.":                      "%s ist beendet.",
	"Start it again to come back here.": "Starte es erneut, um hierher zurückzukehren.",

	// internal/turbine/web (settings.go, library.go — desktop system switches, docs/desktop-design.md §4)
	"Open nzblnk: links with turbine":                                                          "nzblnk:-Links mit turbine öffnen",
	"Start turbine when I log in":                                                              "turbine bei der Anmeldung starten",
	"Show turbine in the Start menu":                                                           "turbine im Startmenü zeigen",
	"This could not be changed: %v.":                                                           "Das ließ sich nicht ändern: %v.",
	"Your session has ended. Log in again in another tab, then test again.":                    "Deine Sitzung ist abgelaufen. Melde dich in einem anderen Tab neu an und teste dann noch einmal.",
	"The test could not be run. Try again.":                                                    "Der Test ließ sich nicht ausführen. Versuch es noch einmal.",
	"This could not be changed. Reload the page and try again.":                                "Das ließ sich nicht ändern. Lade die Seite neu und versuch es noch einmal.",
	"Links do not open with turbine yet.":                                                      "Links öffnen noch nicht mit turbine.",
	"Open links with turbine":                                                                  "Links mit turbine öffnen",
	"nzblnk: links open with turbine now.":                                                     "nzblnk:-Links öffnen jetzt mit turbine.",
	"turbine could not become the handler for nzblnk: links.":                                  "turbine konnte nicht zum Handler für nzblnk:-Links werden.",
	"There is no earlier handler to give nzblnk: links back to, so turbine stays the handler.": "Es gibt keinen früheren Handler, an den sich nzblnk:-Links zurückgeben ließen, daher bleibt turbine der Handler.",

	"Throughput · last minute":              "Durchsatz · letzte Minute",
	"Loaded since the start":                "Seit dem Start geladen",
	"Starts again at zero after a restart.": "Beginnt nach einem Neustart wieder bei null.",
	"WebDAV address":                        "WebDAV-Adresse",
	"Copy":                                  "Kopieren",
	"Filter":                                "Filter",
	"Stream link":                           "Stream-Link",
	"nzblnk link":                           "nzblnk-Link",
	"Copied":                                "Kopiert",
	"Copying failed":                        "Kopieren fehlgeschlagen",
	"Play":                                  "Abspielen",
	"Playing failed":                        "Abspielen fehlgeschlagen",
	"Close":                                 "Schließen",
	"This browser cannot play this file. Choose ‘Playlist’ in the settings to play it with VLC.": "Dieser Browser kann diese Datei nicht abspielen. Wähle in den Einstellungen „Playlist“, um sie mit VLC abzuspielen.",
	"This folder is empty.": "Dieser Ordner ist leer.",
	"The contents of this folder could not be fetched from the news server. Try again in a moment.": "Der Inhalt dieses Ordners ließ sich nicht vom Newsserver laden. Versuch es gleich noch einmal.",
	"The library is mounted on %s.": "Die Bibliothek ist unter %s eingehängt.",
	"Notices":                       "Hinweise",
	"Nothing to report. Gaps in a film and problems with the news server show up here.": "Nichts zu melden. Lücken in einem Film und Probleme mit dem Newsserver erscheinen hier.",
	"%s: a short stretch at %d %% was missing and was skipped.":                         "%s: Ein kurzes Stück bei %d %% fehlte und wurde übersprungen.",
	"%s cannot be played from %d %% on — the file is incomplete on Usenet.":             "%s lässt sich ab %d %% nicht abspielen — die Datei ist im Usenet unvollständig.",
	"Mount folder %s is not available.":                                                 "Der Mount-Ordner %s ist nicht verfügbar.",
	"Log of this run":                                                                   "Protokoll dieses Laufs",
	"Running smoothly.":                                                                 "Läuft rund.",
	"Peak %s MB/s · average %s MB/s":                                                    "Spitze %[1]s MB/s · Mittel %[2]s MB/s",
	"60 s ago":                                                                          "vor 60 s",
	"now":                                                                               "jetzt",
	"%d of %d connections in use":                                                       "%[1]d von %[2]d Verbindungen belegt",
	"Gap":                                                                               "Lücke",
	"Incomplete":                                                                        "Unvollständig",
	"Change folder":                                                                     "Ordner ändern",
	"pmpwrk.conf was changed by hand — restart pmpwrk to use it.":                              "pmpwrk.conf wurde von Hand geändert — starte pmpwrk neu, um sie zu übernehmen.",
	"%s must be between %d and %d.":                                                            "%[1]s muss zwischen %[2]d und %[3]d liegen.",
	"%s cannot be empty.":                                                                      "%s darf nicht leer sein.",
	"%s contains a line break or another control character.":                                   "%s enthält einen Zeilenumbruch oder ein anderes Steuerzeichen.",
	"%s cannot hold ${…} here; such a value is written in pmpwrk.conf.":                        "%s kann hier kein ${…} enthalten; so ein Wert steht in pmpwrk.conf.",
	"%s cannot hold a # first or after a space; pmpwrk.conf would read the rest as a comment.": "%s kann kein # am Anfang oder nach einem Leerzeichen enthalten; pmpwrk.conf läse den Rest als Kommentar.",
	"%s is set in pmpwrk.conf and cannot be changed here.":                                     "%s ist in pmpwrk.conf festgelegt und lässt sich hier nicht ändern.",
	"%s must differ from the source directory.":                                                "%s muss sich vom Quellverzeichnis unterscheiden.",
	"%s has a value pmpwrk cannot read.":                                                       "%s hat einen Wert, den pmpwrk nicht lesen kann.",

	// internal/pumpwerk/web (jobs page)
	"Open pmpwrk by this machine's address or its name in the home network, or set a password in the settings.": "Öffne pmpwrk über die Adresse dieses Rechners oder seinen Namen im Heimnetz, oder setze in den Einstellungen ein Passwort.",
	"Jobs":                  "Aufträge",
	"Source":                "Quelle",
	"Running":               "Läuft",
	"Queue":                 "Warteschlange",
	"Finished":              "Fertig",
	"Preparing the upload.": "Der Upload wird vorbereitet.",
	"%d %% · %s of %s articles · PAR2 alongside (%d %%)": "%[1]d %% · %[2]s von %[3]s Artikeln · PAR2 rechnet nebenher (%[4]d %%)",
	"%d %% · %s of %s articles":                          "%[1]d %% · %[2]s von %[3]s Artikeln",
	"Failed: %s":                                         "Fehlgeschlagen: %s",
	"Stopped.":                                           "Angehalten.",
	"Cannot be uploaded: %s":                             "Kann nicht hochgeladen werden: %s",
	"Not checked yet.":                                   "Noch nicht geprüft.",
	"Waiting for %s; first check at %s.":                 "Warte auf %[1]s; erste Prüfung um %[2]s.",
	"Waiting for %s: %d articles not there yet; next check at %s.":              "Warte auf %[1]s: %[2]d Artikel noch nicht da; nächste Prüfung um %[3]s.",
	"Confirmed at %s %s after the upload.":                                      "Bestätigt bei %[1]s %[2]s nach dem Upload.",
	"%d articles missing at %s %s after the upload.":                            "%[1]d Artikel fehlen bei %[2]s %[3]s nach dem Upload.",
	"Not checked at %s: %s.":                                                    "Nicht geprüft bei %[1]s: %[2]s.",
	"Waiting for %s: the last check did not go through (%s); next check at %s.": "Warte auf %[1]s: die letzte Prüfung ging nicht durch (%[2]s); nächste Prüfung um %[3]s.",
	"%d days":                      "%d Tage",
	"Complete at the check on %s.": "Vollständig bei der Prüfung am %s.",
	"%d segments and %d PAR2 parts missing at the check on %s; repairable from the source.": "%[1]d Segmente und %[2]d PAR2-Teile fehlten bei der Prüfung am %[3]s; aus der Quelle reparierbar.",
	"%d segments and %d PAR2 parts missing at the check on %s; repairable from PAR2.":       "%[1]d Segmente und %[2]d PAR2-Teile fehlten bei der Prüfung am %[3]s; aus PAR2 reparierbar.",
	"%d segments and %d PAR2 parts missing at the check on %s; no longer repairable.":       "%[1]d Segmente und %[2]d PAR2-Teile fehlten bei der Prüfung am %[3]s; nicht mehr reparierbar.",
	"This job is already in the queue or running.":                                          "Dieser Auftrag steht schon in der Warteschlange oder läuft.",
	"This job is uploaded; there is nothing to retry.":                                      "Dieser Auftrag ist hochgeladen; es gibt nichts zu wiederholen.",
	"This job was turned down; retrying would not change that.":                             "Dieser Auftrag wurde abgelehnt; ein neuer Versuch änderte daran nichts.",
	"This job is no longer waiting.":                                                        "Dieser Auftrag wartet nicht mehr.",
	"This job is no longer running.":                                                        "Dieser Auftrag läuft nicht mehr.",
	"This job no longer exists.":                                                            "Diesen Auftrag gibt es nicht mehr.",
	"No upload server set up yet.":                                                          "Noch kein Upload-Server eingerichtet.",
	"Nothing is uploading.":                                                                 "Gerade lädt nichts hoch.",
	"Now at position %d.":                                                                   "Jetzt an Position %d.",
	"Move %s":                                                                               "%s verschieben",
	"Drag, or use the arrow keys":                                                           "Ziehen oder mit den Pfeiltasten",
	"Move up":                                                                               "Nach oben",
	"Move down":                                                                             "Nach unten",
	"Remove from the queue":                                                                 "Aus der Warteschlange nehmen",
	"The queue is empty.":                                                                   "Die Warteschlange ist leer.",
	"Retry":                                                                                 "Wiederholen",
	"Token":                                                                                 "Token",
	"Download NZB":                                                                          "NZB herunterladen",
	"Nothing has finished yet.":                                                             "Noch ist nichts fertig.",
	"Progress":                                                                              "Fortschritt",
	"Post host":                                                                             "Post-Host",
	"Read host":                                                                             "Lese-Host",
	"Newsgroup":                                                                             "Newsgroup",
	"Main directory":                                                                        "Hauptverzeichnis",
	"Source directory":                                                                      "Quellverzeichnis",
	"Done directory":                                                                        "Erledigt-Verzeichnis",
	"Settle time in seconds":                                                                "Ruhezeit in Sekunden",
	"Mode":                                                                                  "Modus",
	"Check every n hours":                                                                   "Prüfen alle n Stunden",
	"Reposts per upload at most":                                                            "Höchstens so oft nachposten je Upload",
	"API token":                                                                             "API-Token",
	"Still being written":                                                                   "Wird noch geschrieben",
	"New":                                                                                   "Neu",
	"In the queue · position %d":                                                            "In der Warteschlange · Platz %d",
	"Uploading":                                                                             "Lädt hoch",
	"Stopped":                                                                               "Angehalten",
	"Failed":                                                                                "Fehlgeschlagen",
	"Uploaded":                                                                              "Hochgeladen",
	"This file already has a job.":                                                          "Für diese Datei gibt es schon einen Auftrag.",
	"This file comes back through Retry.":                                                   "Diese Datei kommt über „Wiederholen“ zurück.",
	"This file is still being written.":                                                     "Diese Datei wird noch geschrieben.",
	"This file cannot be uploaded.":                                                         "Diese Datei lässt sich nicht hochladen.",
	"This folder already has a job.":                                                        "Für diesen Ordner gibt es schon einen Auftrag.",
	"This folder comes back through Retry.":                                                 "Dieser Ordner kommt über „Wiederholen“ zurück.",
	"This folder is still being written.":                                                   "Dieser Ordner wird noch geschrieben.",
	"This folder cannot be uploaded.":                                                       "Dieser Ordner lässt sich nicht hochladen.",
	"Files are not added by hand while the source is automatic.": "Solange die Quelle automatisch ist, werden Dateien nicht von Hand hinzugefügt.",
	"This file is no longer in the source directory.":            "Diese Datei liegt nicht mehr im Quellverzeichnis.",
	"Change":    "Ändern",
	"Manual":    "Manuell",
	"Automatic": "Automatisch",
	"Manual: you choose what goes into the queue, and in which order.":                                               "Manuell: Du wählst, was in die Warteschlange kommt, und in welcher Reihenfolge.",
	"Automatic: a file that lands here goes into the queue on its own once its size has not changed for %d seconds.": "Automatisch: Was hier landet, kommt von selbst in die Warteschlange, sobald sich seine Größe %d Sekunden lang nicht geändert hat.",
	"Switching to automatic enqueues the new file at once.":                                                          "Beim Wechsel auf „Automatisch“ kommt die neue Datei sofort in die Warteschlange.",
	"Switching to automatic enqueues the %d new files at once.":                                                      "Beim Wechsel auf „Automatisch“ kommen die %d neuen Dateien sofort in die Warteschlange.",
	"No source directory is set.":                                                                                    "Es ist kein Quellverzeichnis eingestellt.",
	"Set one in the settings.":                                                                                       "Lege eines in den Einstellungen fest.",
	"Files":                                                                                                          "Dateien",
	"Choose %s":                                                                                                      "%s auswählen",
	"Add %s to the queue":                                                                                            "%s zur Warteschlange hinzufügen",
	"Add to the queue":                                                                                               "Zur Warteschlange hinzufügen",
	"Add the chosen files":                                                                                           "Ausgewählte hinzufügen",
	"No files here.":                                                                                                 "Hier liegen keine Dateien.",
	"Uploaded files move to %s. Nothing is ever deleted: the unchanged file is how aftercare repairs an upload.": "Hochgeladene Dateien wandern nach %s. Gelöscht wird nie: Die unveränderte Datei ist der Weg, auf dem die Nachsorge einen Upload repariert.",
	"No done directory is set, so uploaded files stay here. Nothing is ever deleted.":                            "Es ist kein Erledigt-Verzeichnis eingestellt, hochgeladene Dateien bleiben deshalb hier. Gelöscht wird nie.",

	// internal/pumpwerk/web (header strip)
	"Upload control":    "Upload-Steuerung",
	"Pause the upload":  "Upload anhalten",
	"Resume the upload": "Upload fortsetzen",
	"Paused":            "Angehalten",
	"Goes on at the next article; nothing is posted twice.": "Macht beim nächsten Artikel weiter; nichts wird doppelt gepostet.",
	"Since %s":                    "Seit %s",
	"Uploading · %s":              "Lädt hoch · %s",
	"Article %s of %s · group %s": "Artikel %[1]s von %[2]s · Gruppe %[3]s",
	"Reposting · %s":              "Postet nach · %s",
	"Article %s of %s":            "Artikel %[1]s von %[2]s",
	"Ready":                       "Bereit",
	"One file is waiting.":        "Eine Datei wartet.",
	"%d files are waiting.":       "%d Dateien warten.",
	"%d of %d connections active": "%[1]d von %[2]d Verbindungen aktiv",
	"Throughput":                  "Durchsatz",
	"This file":                   "Diese Datei",
	"Running for":                 "Läuft seit",
	"estimating …":                "wird geschätzt …",
	"%s left":                     "noch %s",
	"about %s":                    "ca. %s",
	"%s · one file":               "%s · eine Datei",
	"%s · %d files":               "%s · %d Dateien",
	"paused":                      "angehalten",
	"The pause holds, but it could not be saved; a restart would forget it.":                     "Die Pause gilt, ließ sich aber nicht speichern; ein Neustart würde sie vergessen.",
	"The upload goes on, but the saved pause could not be removed; a restart would pause again.": "Der Upload läuft weiter, aber die gespeicherte Pause ließ sich nicht entfernen; ein Neustart hielte wieder an.",
	"paused since %s": "angehalten seit %s",

	// cmd/pumpwerk (tray)
	"Uploading · %s · %d %%":        "Lädt hoch · %[1]s · %[2]d %%",
	"Paused since %s":               "Angehalten seit %s",
	"Paused since %s · %s at %d %%": "Angehalten seit %[1]s · %[2]s bei %[3]d %%",
	"Pause":                         "Anhalten",
	"Continue":                      "Fortsetzen",

	// internal/pumpwerk/web (settings page)
	"Articles are posted here.":               "Hierhin werden die Artikel gepostet.",
	"Aftercare reads from here.":              "Hier liest die Nachsorge.",
	"As many as your account allows at once.": "So viele, wie dein Zugang gleichzeitig erlaubt.",
	"Test notification":                       "Mitteilung testen",
	"macOS lets no notifications of %s through. Turn them on in System Settings under Notifications.":                             "macOS lässt keine Mitteilungen von %s durch. Schalte sie in den Systemeinstellungen unter Mitteilungen ein.",
	"The notification could not be sent: %v.":                                                                                     "Die Mitteilung konnte nicht verschickt werden: %v.",
	"A test notification is on its way.":                                                                                          "Eine Testmitteilung ist unterwegs.",
	"The system gave no answer to the test notification within a few seconds.":                                                    "Das System hat auf die Testmitteilung nicht innerhalb weniger Sekunden geantwortet.",
	"Notifications from pmpwrk arrive.":                                                                                           "Mitteilungen von pmpwrk kommen an.",
	"Start pmpwrk when I log in":                                                                                                  "pmpwrk bei der Anmeldung starten",
	"The directories derived from it follow at once; the state directory only after a restart.":                                   "Die davon abgeleiteten Verzeichnisse folgen sofort, das Zustandsverzeichnis erst nach einem Neustart.",
	"Applies at once: the directory is watched anew.":                                                                             "Gilt sofort: Das Verzeichnis wird neu beobachtet.",
	"Applies at the next move.":                                                                                                   "Gilt beim nächsten Verschieben.",
	"How long a file's size must stay unchanged before it counts as landed. Applies at once.":                                     "So lange darf sich die Größe einer Datei nicht ändern, bevor sie als angekommen gilt. Gilt sofort.",
	"0 turns aftercare off.":                                                                                                      "0 schaltet die Nachsorge ab.",
	"Posted articles cannot be taken back; this caps them.":                                                                       "Gepostete Artikel lassen sich nicht zurückholen; das hier begrenzt sie.",
	"A password protects these pages. Scripts and pmpwrk upload use the API token instead.":                                       "Ein Passwort schützt diese Seiten. Skripte und pmpwrk upload nehmen stattdessen das API-Token.",
	"Without a password anyone on the network can add jobs, see tokens and change these settings. The API still needs its token.": "Ohne Passwort kann jeder im Netz Aufträge anlegen, Tokens sehen und diese Einstellungen ändern. Die API braucht weiterhin ihr Token.",
	"A new API token is in force. pmpwrk upload reads it from pmpwrk.conf; scripts need it too.":                                  "Ein neues API-Token gilt. pmpwrk upload liest es aus pmpwrk.conf; Skripte brauchen es ebenfalls.",
	"The password is set. The pages ask for it from now on; the API keeps its token.":                                             "Das Passwort ist gesetzt. Die Seiten fragen ab jetzt danach; die API behält ihr Token.",
	"The password is removed. Anyone on the network can reach the pages again.":                                                   "Das Passwort ist entfernt. Jeder im Netz erreicht die Seiten wieder.",
	"Enter the password as well — it is not kept from the connection test.":                                                       "Gib auch das Passwort ein — der Verbindungstest behält es nicht.",
	"Enter the password again when you change a host or the user name.":                                                           "Gib das Passwort erneut ein, wenn du einen Host oder den Benutzernamen änderst.",
	"The login is set in pmpwrk.conf, so the hosts and the user name change only there too.":                                      "Der Zugang steht in pmpwrk.conf, deshalb ändern sich die Hosts und der Benutzername auch nur dort.",
	"The user name cannot contain a colon here.":                                                                                  "Der Benutzername darf hier keinen Doppelpunkt enthalten.",
	"The server does not offer TLS on this port.":                                                                                 "Der Server bietet auf diesem Port kein TLS an.",
	"From the environment.":                           "Aus der Umgebung.",
	"Not set in the environment.":                     "In der Umgebung nicht gesetzt.",
	"Derived in pmpwrk.conf.":                         "In pmpwrk.conf abgeleitet.",
	"Only the file changes it.":                       "Nur die Datei ändert das.",
	"It is tied to the login written in pmpwrk.conf.": "Er hängt an der Anmeldung aus pmpwrk.conf.",
	"Enter the host first.":                           "Gib zuerst den Host ein.",
	"(not set)":                                       "(nicht gesetzt)",
	"No host is set, and the login is written in pmpwrk.conf: set the host there first.":                                       "Es ist kein Host gesetzt, und der Zugang steht in pmpwrk.conf: Setze den Host zuerst dort.",
	"The second provider's host is not set, and its login is written in pmpwrk.conf: set the host there to turn the check on.": "Der Host des zweiten Anbieters ist nicht gesetzt, und sein Zugang steht in pmpwrk.conf: Setze den Host dort, um die Prüfung einzuschalten.",
	"User name and password": "Benutzername und Passwort",
	"Upload server":          "Upload-Server",
	"Applies from the next job; a running upload is not interrupted.":                                                                                "Gilt ab dem nächsten Auftrag; ein laufender Upload wird nicht unterbrochen.",
	"Block size, PAR2 share, recovery memory, sender, retries, the scripts, the interface's address and the state directory are set in pmpwrk.conf.": "Blockgröße, PAR2-Anteil, Speicher für die Wiederherstellung, Absender, Wiederholungen, die Skripte, die Adresse dieser Oberfläche und das Zustandsverzeichnis stehen in pmpwrk.conf.",
	"Enqueue new files on their own":                                   "Neue Dateien von selbst einreihen",
	"Off, the source page lists them and you choose. Applies at once.": "Ausgeschaltet listet die Quellseite sie, und du wählst. Gilt sofort.",
	"Aftercare":                                                           "Nachsorge",
	"Applies from its next round.":                                        "Gilt ab ihrer nächsten Runde.",
	"Repost what is missing automatically":                                "Fehlendes automatisch nachposten",
	"Only while the unchanged source file is there.":                      "Nur solange die unveränderte Quelldatei da ist.",
	"Rescue from PAR2 automatically when the source is gone":              "Automatisch aus PAR2 retten, wenn die Quelle fehlt",
	"That fetches practically the whole upload back from Usenet.":         "Dafür wird praktisch der ganze Upload aus dem Usenet geholt.",
	"For pmpwrk upload, scripts and /metrics. A new one applies at once.": "Für pmpwrk upload, Skripte und /metrics. Ein neues gilt sofort.",
	"Generate new":    "Neu erzeugen",
	"Second provider": "Zweiter Anbieter",
	"Confirms each upload at a provider on another backbone. It only reads.": "Bestätigt jeden Upload bei einem Anbieter auf einem anderen Backbone. Dabei wird nur gelesen.",
	"Check every upload at a second provider":                                "Jeden Upload bei einem zweiten Anbieter prüfen",
	"Host":                  "Host",
	"Grace period in hours": "Frist in Stunden",
	"How long an upload may take to arrive there.":           "So lange darf ein Upload brauchen, bis er dort ankommt.",
	"Enter the second provider's host to turn the check on.": "Gib den Host des zweiten Anbieters ein, um die Prüfung einzuschalten.",

	// internal/pumpwerk/daemon: why an upload has its colour
	// (docs/pumpwerk-aftercare-design.md §3, §4)
	"A repost is due and runs as soon as nothing else is posting.":                      "Ein Nachposten ist fällig und läuft, sobald nichts anderes mehr postet.",
	"One segment missing at %s; the source is gone and PAR2 can no longer repair it.":   "Bei %s fehlt ein Segment; die Quelle ist weg, und PAR2 kann es nicht mehr reparieren.",
	"%d segments missing at %s; the source is gone and PAR2 can no longer repair them.": "Bei %[2]s fehlen %[1]d Segmente; die Quelle ist weg, und PAR2 kann sie nicht mehr reparieren.",
	"The repost failed: %s": "Das Nachposten ist fehlgeschlagen: %s",
	"Missing at %s — segments: %d, PAR2 parts: %d. pmpwrk reposts them from the source.":                                               "Fehlend bei %[1]s — Segmente: %[2]d, PAR2-Teile: %[3]d. pmpwrk postet sie aus der Quelle nach.",
	"Missing at %s — segments: %d, PAR2 parts: %d. The source is there, but automatic repost is off.":                                  "Fehlend bei %[1]s — Segmente: %[2]d, PAR2-Teile: %[3]d. Die Quelle ist da, aber das automatische Nachposten ist aus.",
	"Something is still missing, and the cap is reached: %d of %d reposts made.":                                                       "Es fehlt noch etwas, und die Grenze ist erreicht: %[1]d von %[2]d Nachposten gemacht.",
	"One segment missing at %s; the source is gone, pmpwrk rescues it from PAR2.":                                                      "Bei %s fehlt ein Segment; die Quelle ist weg, pmpwrk rettet es aus PAR2.",
	"%d segments missing at %s; the source is gone, pmpwrk rescues them from PAR2.":                                                    "Bei %[2]s fehlen %[1]d Segmente; die Quelle ist weg, pmpwrk rettet sie aus PAR2.",
	"One segment missing at %s; the source is gone, PAR2 can still repair it.":                                                         "Bei %s fehlt ein Segment; die Quelle ist weg, PAR2 kann es noch reparieren.",
	"%d segments missing at %s; the source is gone, PAR2 can still repair them.":                                                       "Bei %[2]s fehlen %[1]d Segmente; die Quelle ist weg, PAR2 kann sie noch reparieren.",
	"One PAR2 part missing; the film itself is complete, but its repair cushion is thinner and cannot be restored without the source.": "Ein PAR2-Teil fehlt; der Film selbst ist vollständig, aber sein Reparaturpolster ist dünner und lässt sich ohne die Quelle nicht wiederherstellen.",
	"%d PAR2 parts missing; the film itself is complete, but its repair cushion is thinner and cannot be restored without the source.": "%d PAR2-Teile fehlen; der Film selbst ist vollständig, aber sein Reparaturpolster ist dünner und lässt sich ohne die Quelle nicht wiederherstellen.",
	"One article missing at the second provider %s.":                                                                                   "Beim zweiten Anbieter %s fehlt ein Artikel.",
	"%d articles missing at the second provider %s.":                                                                                   "Beim zweiten Anbieter %[2]s fehlen %[1]d Artikel.",
	"The second provider %s could not be reached to confirm the upload: %s":                                                            "Der zweite Anbieter %[1]s war zur Bestätigung des Uploads nicht erreichbar: %[2]s",
	"The second provider %s could not be reached to confirm the upload.":                                                               "Der zweite Anbieter %s war zur Bestätigung des Uploads nicht erreichbar.",
	"Waiting for the second provider %s to confirm the upload.":                                                                        "Warte darauf, dass der zweite Anbieter %s den Upload bestätigt.",
	"Complete.": "Vollständig.",

	// The aftercare's buttons (internal/pumpwerk/daemon/manual.go).
	"An action for this upload is already running.":                                           "Für diesen Upload läuft schon eine Aktion.",
	"The upload has not finished yet.":                                                        "Der Upload ist noch nicht fertig.",
	"Only an upload that needs attention can be acknowledged.":                                "Nur ein Upload, der Aufmerksamkeit braucht, kann quittiert werden.",
	"The last check found nothing missing.":                                                   "Die letzte Prüfung hat nichts Fehlendes gefunden.",
	"The source is gone or has changed, so the missing articles cannot be reposted from it.":  "Die Quelle ist weg oder verändert, daher lassen sich die fehlenden Artikel nicht aus ihr nachposten.",
	"The source is there; repost the missing articles from it instead of a rescue from PAR2.": "Die Quelle ist da; poste die fehlenden Artikel aus ihr nach, statt sie aus PAR2 zu retten.",
	"An upload is running; try again when it has finished.":                                   "Ein Upload läuft; versuch es wieder, wenn er fertig ist.",
	"PAR2 can no longer repair the upload.":                                                   "PAR2 kann den Upload nicht mehr reparieren.",
	"The cap is reached: %d of %d reposts made.":                                              "Die Grenze ist erreicht: %[1]d von %[2]d Nachposten gemacht.",

	// internal/pumpwerk/web: the aftercare tab and an upload's page
	// (docs/pumpwerk-aftercare-design.md §2, §3).
	"Complete":      "Vollständig",
	"Being handled": "In Arbeit",
	"Needs you":     "Braucht dich",
	"Acknowledged":  "Zur Kenntnis genommen",
	"%d complete · %d being handled · %d need you · %d acknowledged": "%[1]d vollständig · %[2]d in Arbeit · %[3]d brauchen dich · %[4]d zur Kenntnis genommen",
	"1 upload needs you":         "1 Upload braucht dich",
	"%d uploads need you":        "%d Uploads brauchen dich",
	"%s needs you — %s":          "%[1]s braucht dich — %[2]s",
	"%d uploads need you.":       "%d Uploads brauchen dich.",
	"All uploads":                "Alle Uploads",
	"Nothing needs you.":         "Nichts braucht dich.",
	"Only what needs you":        "Nur, was dich braucht",
	"Show all":                   "Alle zeigen",
	"Size":                       "Größe",
	"Last check":                 "Letzte Prüfung",
	"%s · %s articles":           "%[1]s · %[2]s Artikel",
	"There, unchanged.":          "Da, unverändert.",
	"Gone or changed.":           "Weg oder verändert.",
	"Where something is missing": "Wo etwas fehlt",
	"One cell is one segment, from the start of the file to its end.": "Eine Zelle ist ein Segment, vom Anfang der Datei bis zu ihrem Ende.",
	"One cell ≈ %s segments, from the start of the file to its end.":  "Eine Zelle ≈ %s Segmente, vom Anfang der Datei bis zu ihrem Ende.",
	"Upload server · %s":                       "Upload-Server · %s",
	"Second provider · %s":                     "Zweiter Anbieter · %s",
	"Nothing missing.":                         "Nichts fehlt.",
	"One article missing.":                     "Ein Artikel fehlt.",
	"%d articles missing.":                     "%d Artikel fehlen.",
	"PAR2 cushion":                             "PAR2-Polster",
	"%d blocks missing — PAR2 covers up to %d": "%[1]d Blöcke fehlen — PAR2 deckt bis zu %[2]d ab",
	"1 block missing — PAR2 covers up to %d":   "1 Block fehlt — PAR2 deckt bis zu %d ab",
	"Shown after the next check.":              "Wird nach der nächsten Prüfung angezeigt.",
	"No PAR2 was posted.":                      "Es wurde kein PAR2 gepostet.",
	"No longer repairable.":                    "Nicht mehr reparierbar.",
	"Repair":                                   "Reparieren",
	"Repost missing":                           "Fehlendes nachposten",
	"Rescue from PAR2":                         "Aus PAR2 retten",
	"Check now":                                "Jetzt prüfen",
	"Rescue from PAR2 does not need the source, but it fetches practically the whole upload from Usenet.": "„Aus PAR2 retten“ braucht die Quelle nicht, holt dafür aber praktisch den ganzen Upload aus dem Usenet.",
	"Checking …":             "Prüfe …",
	"Acknowledging …":        "Wird vermerkt …",
	"Reposting …":            "Poste nach …",
	"Rescuing from PAR2 …":   "Rette aus PAR2 …",
	"Deferred while paused.": "Bis nach der Pause zurückgestellt.",
	"Acknowledged; the upload stays grey until its finding changes.": "Zur Kenntnis genommen; der Upload bleibt grau, bis sich sein Befund ändert.",

	"Folder":   "Ordner",
	"One file": "Eine Datei",
	"%d files": "%d Dateien",
	"One entry was left out: a symbolic link, a special file or a hidden name.": "Ein Eintrag wurde ausgelassen: ein symbolischer Link, eine Sonderdatei oder ein versteckter Name.",
	"%d entries were left out: symbolic links, special files or hidden names.":  "%d Einträge wurden ausgelassen: symbolische Links, Sonderdateien oder versteckte Namen.",

	"One directory segment is down to one copy.":  "Ein Verzeichnissegment ist nur noch einmal vorhanden.",
	"%d directory segments are down to one copy.": "%d Verzeichnissegmente sind nur noch einmal vorhanden.",
	"The directory of this folder would be %d bytes long, but at most 64 MiB are allowed: the folder holds too many entries or too long names.": "Das Verzeichnis dieses Ordners wäre %d Bytes lang, erlaubt sind höchstens 64 MiB: Der Ordner hat zu viele Einträge oder zu lange Namen.",
	"The source %s now holds other names or sizes than when its token was made; it is no longer the same source.":                               "Die Quelle %s enthält jetzt andere Namen oder Größen als beim Erzeugen ihres Tokens; es ist nicht mehr dieselbe Quelle.",
	"%s already exists, so nothing can be copied under that name. Remove it if it is a leftover.":                                               "%s gibt es schon, deshalb lässt sich unter diesem Namen nichts kopieren. Entferne es, wenn es ein Überbleibsel ist.",
}
