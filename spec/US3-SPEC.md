# U/S3 — Usenet Simplified Streaming Specification (USSS / US3)

**Formatversionen 1 und 2 — Entwurf, Stand 2026-12-12** (Revision 3: Abschnitt 13 ergänzt)

Dieses Dokument beschreibt zwei Formatversionen nebeneinander. Version 1 legt
eine einzelne Datei als ZIP-Strom ab, Version 2 (Abschnitt 13) einen Ordner
als 7z-Strom. Version 1 bleibt gültig: Wer Version 1 liest, braucht nichts
aus Abschnitt 13. Die Abschnitte 12 und 13.11 beschreiben, was noch keine
Implementierung tut.

US3 definiert ein Format, um eine Mediendatei oder einen Ordner als
AES-256-verschlüsselten, 7-Zip-kompatiblen Strom im Usenet abzulegen, sodass
sie

1. **direkt streambar** sind (wahlfreier Zugriff über HTTP-Range → NNTP-Artikel), und
2. **legacy-kompatibel** bleiben (alle Artikel in Reihenfolge = gültige, mit
   Standard-Tools + Passwort öffenbare ZIP-Datei, in Version 2 ein gültiges
   7z-Archiv).

Der gesamte Zugriff — Fundort *und* Entschlüsselung — hängt an genau einem
Geheimnis: dem **US3-Token**.

Schlüsselwörter **MUSS**, **DARF NICHT**, **SOLLTE** sind im Sinne von RFC 2119
zu verstehen.

---

## 1. Token (Seed)

Das Token beginnt mit dem Präfix `us3`, gefolgt von URL-sicherem Base64
(RFC 4648 §5, **ohne Padding**) eines binären Blobs von **55 Bytes**.

Beispiel:

```
us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGPIQ
```

### 1.1 Blob-Layout

| Offset | Länge | Feld            | Typ / Kodierung                  |
|-------:|------:|-----------------|----------------------------------|
| 0      | 1     | version         | uint8, aktuell immer `1`         |
| 1      | 32    | seed value      | 256 Bit kryptographischer Zufall |
| 33     | 8     | file size       | uint64 LE, Bytes                 |
| 41     | 4     | creation time   | uint32 LE, Unix-Zeit, **unsigned** |
| 45     | 2     | block size      | uint16 LE, Posting-Blockgröße in KiB (×1024) |
| 47     | 3     | extension       | 3 × `a–z`/`0–9`                  |
| 50     | 1     | recovery        | uint8, PAR2-Redundanz in Prozent |
| 51     | 4     | crc-32          | uint32 LE, CRC-32 (IEEE / PKZIP) über Bytes 0–50 |

LE = Little Endian. Base64-Länge des Blobs: 74 Zeichen.

Reader MÜSSEN ein Token ablehnen, dessen Base64 nicht kanonisch ist: Das
erneute Kodieren des dekodierten Blobs MUSS die Eingabe exakt wiedergeben.
Die 55 Bytes belegen 440 Bit, 74 Base64-Zeichen tragen 444; diese vier
überzähligen Bit gehören nicht zum Blob und liegen damit auch nicht unter
der CRC. Ohne diese Prüfung dekodieren **16 verschiedene Endzeichen zum
selben Token**, und ein Tippfehler an letzter Stelle bliebe unbemerkt.

### 1.2 Felder im Detail

- **version** — Layout-Version des Blobs. Unbekannte Versionen MÜSSEN vom
  Reader abgelehnt werden. Die Version fließt über den Ableitungsschlüssel `K`
  (Abschnitt 2) automatisch in alle Ableitungen ein; v1 und v2 mit identischem
  Seed erzeugen disjunkte Namensräume.
- **seed value** — MUSS aus einem CSPRNG stammen. Ein Seed identifiziert genau
  **einen** Upload (siehe MUSS-Regeln, Abschnitt 9.1).
- **file size** — Größe der Original-Mediendatei (Plaintext) in Bytes. Daraus
  ist die exakte ZIP-Stromgröße und Segmentanzahl ableitbar (Abschnitt 4.3);
  es ist kein Netzwerkzugriff und kein Probing nötig.
- **creation time** — Upload-Zeitpunkt, unsigned (gültig bis 2106). Dient
  ausschließlich der Retention-Abschätzung; Implementierungen DÜRFEN NICHT
  kryptographisch davon abhängen.
- **block size** — Roh-Payload eines Usenet-Artikels **vor** yEnc-Kodierung,
  in KiB. Wert 375 ⇒ 384.000 Bytes. Gültiger Bereich: **128–1000**
  (131.072–1.024.000 Bytes); Werte außerhalb MÜSSEN abgelehnt werden.
  Durch die KiB-Granularität ist jede Blockgröße ein Vielfaches von 16
  (AES-Blockgröße) — Artikel- und AES-Blockgrenzen fallen stets zusammen.
- **extension** — die Endung der Originaldatei (`mkv`, `mp4`, …): genau drei
  Bytes, jedes aus `a–z` oder `0–9`; ein Writer schreibt sie klein. Bestimmt
  den Dateinamen im ZIP (`stream.` + extension, Abschnitt 4) und den
  MIME-Type beim Serving, und sie wird Teil des Pfads, unter dem ein Reader
  den Eintrag anbietet (Abschnitt 11.3). Andere Längen und andere Zeichen
  sind in v1 nicht zulässig; ein Reader MUSS ein Token mit einer solchen
  Endung ablehnen — ein `/` oder `.` darin würde sonst in einen Dateipfad
  gelangen. Ein Writer DARF eine längere oder kürzere Endung auf eine
  dreistellige abbilden, die dasselbe Containerformat bezeichnet (`mpeg` →
  `mpg`, `m2ts` → `mts`, `webm` → `mkv`); im Token und im ZIP steht dann die
  abgebildete Endung. Gibt es keine eindeutige Entsprechung, lehnt der
  Writer die Datei ab, statt zu raten.
- **recovery** — PAR2-Redundanz in Prozent. `0` = kein PAR2 vorhanden.
  `1–100` = Redundanzanteil. Werte > 100 sind reserviert und MÜSSEN
  abgelehnt werden. Der Prozentsatz bezieht sich auf die Anzahl der
  PAR2-Blöcke (Abschnitt 7.1), nicht auf Bytes; da das Blockraster den
  gesamten Strom abdeckt, entspricht die Recovery-Datenmenge demselben
  Anteil von `zipSize`. Ein Writer, der die Recovery-Daten im Speicher
  hält, braucht daher rund `recovery` Prozent der Dateigröße als RAM.
- **crc-32** — schützt das Token gegen Tippfehler/Transportfehler
  (Base64 hat keine eigene Fehlererkennung). Reader MÜSSEN den CRC prüfen,
  bevor irgendeine Ableitung erfolgt.

---

## 2. Schlüsselableitung

### 2.1 Ableitungsschlüssel K

```
K = Blob[0 .. 51)        # alle Felder AUSSER crc-32, also 51 Bytes
```

`K` enthält Version, Seed **und alle Parameter**. Jede Änderung an Version,
Blockgröße, Dateigröße etc. öffnet damit automatisch einen frischen
Namensraum — Kollisionen zwischen abweichenden Uploads sind strukturell
ausgeschlossen, nicht nur verboten.

Alle Ableitungen verwenden **HMAC-SHA-256** mit Schlüssel `K`:

```
H(ctx) = HMAC-SHA256(key = K, message = ctx)
```

### 2.2 Ableitungstabelle

| Zweck               | Kontext (ASCII, exakte Bytes)               | Ergebnis |
|---------------------|---------------------------------------------|----------|
| ZIP-Passwort        | `us3/pass`                                  | 32 Bytes → base64url ohne Padding = 43 Zeichen |
| AES-Salt (WinZip)   | `us3/salt`                                  | erste 16 Bytes |
| Segment-Message-ID  | `us3/seg` ‖ LE64(i) ‖ uint8(gen)            | Message-ID (Abschnitt 3) |
| PAR2-Message-ID     | `us3/par` ‖ LE64(j) ‖ uint8(gen)            | Message-ID (Abschnitt 3) |
| Artikelname         | `us3/name`                                  | erste 8 Bytes → base32 kleingeschrieben = 13 Zeichen |

`i` = Segmentindex im ZIP-Strom (ab 0), `j` = Segmentindex im PAR2-Strom
(ab 0), `gen` = Generation (Abschnitt 6), initial 0.

Das Passwort ist bewusst tippbar (43 base64url-Zeichen), damit der
Legacy-Pfad — Download aller Artikel, Öffnen mit 7-Zip — ohne Tooling
funktioniert. Die schwache KDF des WinZip-Formats (PBKDF2-HMAC-SHA1,
1000 Iterationen) ist unkritisch, weil das Passwort 256 Bit Entropie trägt.

Der deterministische Salt erlaubt es dem Reader, den AES-Schlüssel **ohne
Netzwerkzugriff** allein aus dem Token zu berechnen (kein Fetch von
Segment 0 vor dem ersten Seek nötig). Die Sicherheitsbedingung dafür steht
in Abschnitt 9.1.

---

## 3. Message-ID-Format

Aus `d = H(ctx)` (32 Bytes) wird die Message-ID wie folgt gebildet:

```
local = base32(d[0..15))   # RFC-4648-Base32, kleingeschrieben, ohne Padding → 24 Zeichen
label = base32(d[15..20))  # dito → 8 Zeichen
tld   = { 0: "net", 1: "com", 2: "org" }[ d[20] mod 3 ]

message-id = "<" local "@" label "." tld ">"
```

Beispiel: `<tenerflxp2jcdw3sst47ehsm@qfp3gwjv.net>`

Eigenschaften:

- **Keine Verkettbarkeit:** Auch der Domain-Teil ist pro Segment abgeleitet.
  Segmente desselben Archivs teilen kein sichtbares Merkmal.
- **Eindeutigkeit:** 120 Bit im Local-Part + 40 Bit im Label; zufällige
  Kollisionen sind praktisch ausgeschlossen.
- **Einwegfunktion:** Aus veröffentlichten Message-IDs ist `K` nicht
  rekonstruierbar.

---

## 4. ZIP-Container

### 4.1 Aufbau

Der ZIP-Strom enthält **genau eine Datei** mit dem Namen
`stream.` + extension (immer 10 Bytes), Kompressionsmethode **STORE**,
verschlüsselt nach WinZip **AE-2** (AES-256). Reihenfolge im Strom:

```
[Local File Header + Extrafelder]           71 Bytes, konstant
[salt (16) | pwVerify (2)]                  18 Bytes
[AES-256-CTR(plaintext)]                    fileSize Bytes
[HMAC-SHA1-Trailer]                         10 Bytes
[Central Directory Entry]                   87 Bytes, konstant
[ZIP64 End of Central Directory Record]     56 Bytes
[ZIP64 EOCD Locator]                        20 Bytes
[End of Central Directory]                  22 Bytes
```

Verbindliche Layout-Regeln (nur so ist die Stromgröße aus dem Token
ableitbar):

- Dateiname exakt 10 Bytes (`stream.` + 3 Zeichen Endung).
- ZIP64-Extrafeld wird **immer** geschrieben (20 Bytes: Header 4 +
  Original- und Komprimiertgröße je 8), auch bei kleinen Dateien;
  die 32-Bit-Größenfelder stehen auf `0xFFFFFFFF`.
- AES-Extrafeld `0x9901` (11 Bytes): Vendor-Version 2 (AE-2), Vendor `AE`,
  Strength 3 (AES-256), echte Methode 0 (STORE). CRC-32 im Header = 0
  (AE-2-Vorgabe).
- Extrafeld-Reihenfolge: ZIP64, dann AES.
- „Compressed size“ = fileSize + 28 (Salt + Verifier + Daten + Trailer).
- Jedes Header-Feld MUSS über alle Läufe konstant sein. Insbesondere steht
  der DOS-Zeitstempel fest auf **1980-01-01 00:00** (Datum `0x0021`, Zeit
  `0x0000`); ebenso DÜRFEN Versionsfelder, Flags und Attribute NICHT
  variieren. Die aktuelle Zeit einzutragen machte es unmöglich, ein
  repariertes Segment bytegleich neu zu posten, wie es Abschnitt 9.1,
  Regel 2 verlangt. Werkzeuge zeigen das feste Datum als Änderungszeit an.

### 4.2 Verschlüsselung (WinZip AE-2, Kurzreferenz)

- Schlüsselmaterial: `PBKDF2-HMAC-SHA1(password, salt, 1000 Iterationen,
  66 Bytes)` → 32 B AES-Key ‖ 32 B HMAC-SHA1-Key ‖ 2 B Passwort-Verifier.
- Modus: AES-CTR mit **16-Byte-Zähler, Little Endian, Startwert 1** für den
  ersten Block (abweichend von Standard-CTR-Implementierungen, die
  Big Endian inkrementieren!).
- Wahlfreier Zugriff: Plaintext-Offset `off` ⇒ Blockindex `b = off div 16`
  ⇒ Zählerwert `b + 1`. Jedes Byte ist unabhängig entschlüsselbar.
- Integrität: Der AE-2-Trailer (HMAC-SHA1 über den Ciphertext, erste
  10 Bytes) sichert nur den Gesamtstrom und wird beim Streaming **nicht**
  geprüft. Segmentintegrität beim Streaming sichert stattdessen der
  yEnc-CRC32 des Artikels; Implementierungen SOLLTEN zusätzlich verifizieren,
  dass die dekodierte Segmentlänge exakt der erwarteten entspricht.

### 4.3 Größenformel

```
zipSize   = fileSize + 284
blockLen  = blockSize × 1024
nSeg      = ⌈ zipSize / blockLen ⌉
```

Segment `i` trägt die ZIP-Strom-Bytes `[i·blockLen, min((i+1)·blockLen, zipSize))`.
Nur das letzte Segment darf kürzer als `blockLen` sein.

Konstanten für die Offset-Arithmetik beim Lesen:

```
DATA_START = 71 + 18 = 89        # ZIP-Strom-Offset des ersten Ciphertext-Bytes
zipOff(v)  = 89 + v              # v = Byte-Offset im Video (Plaintext)
segIdx(v)  = zipOff(v) div blockLen
```

---

## 5. Chunking, Kodierung, Posting

- Jedes Segment wird einzeln **yEnc**-kodiert (mit `pcrc32`-Trailer) und als
  ein Artikel gepostet; die Message-ID wird gemäß Abschnitt 2.2/3 **vorab
  berechnet** und im `Message-ID`-Header gesetzt.
- Über die vier stets maskierten Bytes hinaus MÜSSEN Kodierer auch `.`,
  TAB und Leerzeichen am Zeilenanfang sowie TAB und Leerzeichen am
  Zeilenende maskieren. Sonst zerstören das NNTP-Dot-Stuffing oder Server,
  die abschließenden Leerraum kürzen, den Artikel unbemerkt.
- **Die Artikelgröße ist nicht `blockLen`.** Bei ciphertext-artigem Inhalt
  schlägt yEnc rund **3,2 %** auf (4 von 256 Werten werden immer maskiert,
  dazu CRLF alle 128 Zeichen). Ein Artikel misst damit etwa
  `blockLen × 1,032` plus rund 150 Bytes Marken. Bei der Obergrenze
  `blockSize` = 1000 sind das ~1.057.000 Bytes — mehr als das 1-MiB-Limit,
  das manche Provider durchsetzen. Writer SOLLTEN daher bei `blockSize`
  ≤ 990 bleiben, sofern das Limit des Providers nicht als höher bekannt
  ist. Der theoretische Höchstfall verdoppelt die Nutzlast, kann bei
  AES-CTR-Ausgabe aber nicht eintreten.
- Der Dateiname im yEnc-Header MUSS der abgeleitete Artikelname
  (Abschnitt 2.2) plus `.zip` sein — nichtssagend, aber reproduzierbar und
  identisch mit dem Namen, auf den sich das PAR2-Set bezieht
  (Abschnitt 7.3). Ein Downloader benennt die zusammengesetzte Datei
  danach; fielen beide auseinander, beschriebe PAR2 eine Datei, die
  nirgends existiert. Das Subject SOLLTE denselben Namen tragen; der
  From-Header SOLLTE ein **konsistentes Pseudonym** sein — pro Artikel wechselnde Fantasie-Identitäten wirken wie
  Header-Fälschung und kollidieren mit üblichen Provider-AUPs.
- Es wird in genau **eine** Binary-Newsgroup gepostet (kein Crossposting).
- Nennt der Server in seiner `240`-Antwort eine **abweichende** Message-ID,
  MUSS der Poster den Upload als gescheitert behandeln und unter der
  nächsten Generation neu posten (Abschnitt 6). Die ID des Servers zu
  übernehmen — wie es allgemeine Uploader tun — machte das Segment dauerhaft
  unauffindbar, denn der Reader leitet IDs ausschließlich aus dem Token ab.
  Die beiden Hälften liegen dabei auf verschiedenen Ebenen: Der Poster MUSS
  den Fehlschlag melden und darf den Artikel **nicht** unter derselben
  Generation wiederholen — das ergäbe dieselbe ID und dasselbe Ergebnis. Die
  **Neuvergabe unter `gen+1` obliegt der aufrufenden Ebene**, denn sie setzt
  Zustand voraus, den ein einzelner Durchlauf nicht hat: Welche Generation
  als Nächstes frei ist, steht in der Bestandsaufnahme des Uploads
  (Abschnitt 6), nicht im laufenden POST. Ein Poster, der von sich aus
  `gen+1` wählte, überschriebe womöglich eine Generation, die anderswo
  bereits vergeben ist.
- Der Poster SOLLTE nach dem Upload jedes Segment per `STAT` verifizieren,
  und zwar gegen den **lesenden** Server. Provider trennen Post- und
  Lese-Hosts mitunter (mancher Anbieter nimmt Artikel nur auf einem eigenen
  Posting-Host an, während der Lese-Host nur liest); ein `STAT` gegen den
  Posting-Host besagt nichts darüber, was der Reader später sieht. Gemessene Propagation
  zwischen beiden: unter vier Sekunden.

---

## 6. Generationen (Wiederherstellungs-Byte in der Ableitung)

Message-IDs sind im Usenet global einmalig; ein Re-Post unter einer bereits
existierenden ID wird abgelehnt, solange der Artikel auf irgendeinem Peer
noch lebt. Deshalb enthält jede ID-Ableitung ein **Generations-Byte**
`gen` (uint8, initial 0):

- **Erst-Upload:** alle Segmente mit `gen = 0`.
- **Repair:** Ein verlorenes Segment `i` wird bytegleich rekonstruiert
  (aus PAR2) und unter `gen(i) + 1` neu gepostet. Nur das betroffene
  Segment wechselt die Generation; es wird kein Zustand gespeichert.
- **Reader:** Liefert `ARTICLE` (oder `HEAD`; nie `STAT` allein, §7.7)
  für `(i, gen)` ein 430 (nicht vorhanden), probiert der Reader
  aufsteigend `gen+1, gen+2, …` bis Erfolg oder bis zum Limit `MAX_GEN`
  (empfohlen: 8, konfigurierbar). Erst danach gilt das Segment als
  verloren. Gefundene Generationen SOLLTEN pro Sitzung gecacht werden.
- Reparierte Segmente MÜSSEN bytegleich zum Original sein (gleicher
  Ciphertext). Es ist verboten, unter einer neuen Generation veränderten
  Inhalt zu posten.

Damit bleibt das System vollständig zustandslos: Token rein, alles andere
ist ableitbar oder erfragbar.

---

## 7. PAR2-Redundanz

Bei `recovery > 0` erzeugt der Writer PAR2-Daten über den **ZIP-Strom**
(Ciphertext; PAR2 selbst wird nicht zusätzlich verschlüsselt). Das Ergebnis
ist ein zweiter Bytestrom, der mit derselben `blockLen` gechunkt und unter
den `us3/par`-IDs gepostet wird. PAR2-Artikel unterliegen derselben
Generationslogik wie Segmente (Abschnitt 6).

Alles in diesem Abschnitt ist aus dem Token ableitbar. Der Reader DARF NICHT
darauf angewiesen sein, einen PAR2-Artikel zu holen, um die Gestalt des
PAR2-Stroms zu erfahren.

### 7.1 Blockgeometrie

Die PAR2-Blockgröße ist ein **Vielfaches** der Posting-Blockgröße:

```
M            = max(1, ⌈ zipSize / (4096 × blockLen) ⌉)
par2BlockLen = M × blockLen
nBlocks      = ⌈ zipSize / par2BlockLen ⌉
parityBlocks = ⌈ recovery × nBlocks / 100 ⌉
```

PAR2-Block `b` deckt die ZIP-Strom-Bytes
`[b·par2BlockLen, min((b+1)·par2BlockLen, zipSize))` ab; der letzte Block
wird für alle Hash- und Codierungszwecke mit Nullen auf `par2BlockLen`
aufgefüllt. Posting-Segment `i` liegt damit in PAR2-Block `⌊i / M⌋`.

Zwei Eigenschaften folgen konstruktionsbedingt und DÜRFEN NICHT als
eigenständige Nebenbedingungen behandelt werden:

- `nBlocks ≤ 4096`, sicher unterhalb des PAR2-Limits von **32.768**
  Quellblöcken (siehe 7.2). Ohne den Faktor `M` bräuchte ein 20-GB-Upload
  bei `blockSize = 375` genau 52.084 Blöcke — ein gültiges PAR2-Set
  existierte dann nicht.
- Der Rechenaufwand `zipSize × parityBlocks` bleibt gedeckelt. Er würde
  sonst quadratisch mit der Dateigröße wachsen; siehe 7.6.

`par2BlockLen` ist stets ein Vielfaches von 1024 und erfüllt damit die
PAR2-Vorgabe, dass die Slice-Größe ein Vielfaches von 4 sein muss.

### 7.2 Codierung

Codiert wird mit Reed-Solomon über GF(2¹⁶) nach PAR 2.0, Little Endian:

```
recovery[r] = Σ_b  const_b ^ r  ×  data_b        für r = 0 … parityBlocks−1
```

`const_b` ist die `b`-te Zweierpotenz der Ordnung 65535, also der `b`-te
Wert `2^n`, für den `n mod 3 ≠ 0`, `n mod 5 ≠ 0`, `n mod 17 ≠ 0` und
`n mod 257 ≠ 0` gilt. Genau 32.768 solcher Konstanten existieren — daher
rührt die Obergrenze der Quellblöcke. Der Exponent `r` wird in das
Recovery-Slice-Paket geschrieben.

### 7.3 Aufbau des Stroms

Der PAR2-Strom besteht aus Standard-PAR-2.0-Paketen (64-Byte-Header:
`PAR2\0PKT` ‖ Länge ‖ Paket-MD5 ‖ Recovery-Set-ID ‖ Typ). Er beschreibt
**genau eine Datei**, die den abgeleiteten Artikelnamen (Abschnitt 2.2)
plus `.zip` tragen MUSS — denselben Namen, den auch der yEnc-Kopf und der
Legacy-Export verwenden — mit Länge `zipSize` und Slice-Größe
`par2BlockLen`. Das Creator-Paket MUSS den ASCII-String `us3` enthalten.

Das **Index-Set** ist die Paketfolge

```
Main ‖ File Description ‖ Input File Slice Checksum ‖ Creator
```

und wird vor jeder Gruppe von 64 Recovery-Slice-Paketen wiederholt, dazu
einmal am Ende:

```
[Index-Set] [Recovery 0…63] [Index-Set] [Recovery 64…127] … [Index-Set]
```

Die Wiederholung ersetzt, was dateibasiertes PAR2 durch Kopieren der
Index-Pakete in jedes `volXX+YY.par2`-Volume erreicht: Der Verlust der ersten
Artikel des PAR2-Stroms darf nicht das ganze Set für Legacy-Tools unbrauchbar
machen. Ein US3-Reader ist darauf nicht angewiesen, da er alle Parameter aus
dem Token ableitet.

Anmerkung zum One-Pass-Betrieb: Die Recovery-Set-ID ist `MD5` des
Main-Paket-Bodys, der nur von Slice-Größe und File-ID abhängt, und die
File-ID ist `MD5(MD5-16k ‖ zipSize ‖ "stream.zip")`. Alle Eingaben stehen
nach den ersten 16.384 Bytes des ZIP-Stroms fest; Recovery-Slice-Pakete sind
also serialisierbar, ohne die Quelle zu puffern.

### 7.4 Größenformel

Mit dem obigen Aufbau liegen alle Paketlängen fest:

```
indexLen   = 360 + pad4(len(name)) + 20 × nBlocks
                                       # Main 92 + FileDesc (120 + pad4(name))
                                       #  + IFSC (80 + 20·nBlocks) + Creator 68
                                       # Name mit 17 Zeichen → pad4 = 20 → 380 + 20·nBlocks
recvLen    = 68 + par2BlockLen
nGroups    = ⌈ parityBlocks / 64 ⌉

par2Size   = (nGroups + 1) × indexLen + parityBlocks × recvLen
nPar2Seg   = ⌈ par2Size / blockLen ⌉
```

PAR2-Segment `j` trägt die PAR2-Strom-Bytes
`[j·blockLen, min((j+1)·blockLen, par2Size))`.

### 7.5 Reparatur

Ein verlorenes Posting-Segment zu rekonstruieren erfordert den PAR2-Block,
der es enthält, und einen PAR2-Block zu rekonstruieren erfordert **alle
übrigen Quellblöcke** — also den gesamten ZIP-Strom. Das ist Reed-Solomon
inhärent und keine Eigenschaft dieses Formats. Implementierungen SOLLTEN
Verluste aus Health-Checks sammeln und gebündelt reparieren statt einzeln.

### 7.6 Bewusste Abwägung

`par2BlockLen > blockLen` zu wählen vergröbert die Reparaturgranularität: Ein
einzelner verlorener Artikel verbraucht einen ganzen Recovery-Block. Bei
`M = 3` und 12 % Redundanz bleiben statt 12 % nur noch rund 4 % *verstreuter*
Artikelverluste reparierbar. Bei *geclustertem* Verlust — ganze Bereiche
fallen weg, der im Usenet häufigere Fall — bleiben es die vollen 12 %.

Die Alternative `par2BlockLen = blockLen` erhält die feinere Granularität,
macht die PAR2-Erzeugung aber zum Flaschenhals des Uploads: Für das
durchgerechnete Beispiel in Abschnitt 10 verdreifacht sie den Rechenaufwand
von 2,3 TB auf 6,9 TB GF-Operationen, und der Faktor wächst mit der
Dateigröße. Die Konstante 4096 in 7.1 ist der einzige Punkt, an dem diese
Abwägung eingestellt wird.

Der RAM-Bedarf wird von `M` *nicht* berührt: Der Recovery-Puffer beträgt
unabhängig davon `recovery` Prozent von `zipSize`.

### 7.7 Bestandsprüfung

`STAT` und `HEAD` antworten bei manchen Servern aus einem Index, der den Body
überdauert: Der Artikel wird als vorhanden gemeldet, `ARTICLE` und `BODY`
liefern dennoch dauerhaft `430`. Ein `223` beweist deshalb nicht, dass der
Artikel lesbar ist. Die Messung steht in `docs/spike-stat-body.md`.

Ein periodischer Health-Check DARF sich NICHT allein auf `STAT` stützen. Er
SOLLTE `HEAD` verwenden, das besser, aber nicht ausreichend ist, und
zusätzlich eine wechselnde Stichprobe der gefundenen Artikel per `ARTICLE`
oder `BODY` vollständig abrufen. Fehlt in der Stichprobe ein Body, SOLLTE die
Prüfung für dieses Upload auf alle Artikel ausgeweitet werden.

---

## 8. Reader / Streaming-Ablauf

1. Token parsen, CRC prüfen, Version prüfen, `K` bilden.
2. Passwort, Salt → AES-Key lokal berechnen (kein Netzwerkzugriff).
3. `zipSize`, `nSeg`, `DATA_START` aus Token berechnen.
4. HTTP-Range-Request `[a, b]` auf das Video ⇒ ZIP-Offsets
   `[89+a, 89+b]` ⇒ Segmentindizes ⇒ Artikel parallel fetchen
   (Generationslogik), yEnc dekodieren, CRC prüfen.
5. Ciphertext-Bytes zusammensetzen, CTR-Zähler aus dem absoluten
   Ciphertext-Offset (`zipOff − 89`) berechnen, XOR, ausliefern.
   MIME-Type aus `extension`.
6. Sequentielle Zugriffsmuster SOLLTEN mit Read-Ahead (5–10 Segmente) und
   einem Segment-LRU-Cache bedient werden. Die Tiefe DARF die Zahl der
   verfügbaren Verbindungen NICHT überschreiten: Der Gewinn ist das
   Kleinere von beidem, und was darüber hinaus vorausgelesen wird, belegt
   die Verbindungen, auf die ein echter Zugriff dann wartet. Das Fenster
   wird bei jedem Zugriff aufgefüllt, nicht um eins weitergerückt — eine
   Tiefe von eins hält die Kette nie länger als ein Segment und wirkt wie
   gar kein Read-Ahead. Ein fehlgeschlagener Vorgriff ist **keine**
   Fehlstelle nach §8.1: Er wird verworfen, zählt nicht in den Lauf
   aufeinanderfolgender Verluste und wird nicht als gefüllte Stelle
   gemeldet — niemand hat diese Bytes angefordert.
   Zu beachten: Beim Streaming wird der ZIP-Header nie gelesen — der Reader
   springt direkt auf `89 + v`. Von den 284 Overhead-Bytes sind **274 allein
   aus dem Token ableitbar**: die 89 Bytes am Kopf (Local Header, Salt,
   Prüfwert) und die 185 Bytes am Schluss (Central Directory, ZIP64-EOCD,
   Locator, EOCD). Nur die 10 Bytes des AE-2-HMAC nicht, da dieser den
   gesamten Ciphertext abdeckt. Ein Reader DARF deshalb den Kopf von
   Segment 0 oder den Schluss des letzten Segments lokal erzeugen, wenn
   diese Artikel verloren sind und PAR2 sie nicht wiederherstellt; nur der
   Ciphertext-Anteil muss tatsächlich beschafft werden.
7. **Legacy-Export:** alle Segmente `0 … nSeg−1` in Reihenfolge
   konkatenieren ⇒ fertige ZIP-Datei, die den abgeleiteten Namen tragen MUSS;
   Passwort dem Nutzer anzeigen.

   Der PAR2-Strom DARF NICHT als eine einzige Datei geschrieben werden.
   Klassische Werkzeuge behandeln eine reine `.par2` als *Index*-Datei
   und weisen eine zurück, die Recovery-Pakete enthält — gopar bricht
   mit „recovery packets found in index file“ ab. Der Exporter liest
   die konkatenierten PAR2-Segmente deshalb paketweise und verteilt sie:

   - `<name>.zip.par2` — ein Index-Set, keine Recovery-Pakete;
   - `<name>.zip.volXX+YY.par2` — ein Index-Set plus Recovery-Pakete,
     exponentiell aufgeteilt (1, 2, 4, 8, … Blöcke), wobei `XX` der
     Exponent des ersten Blocks in der Datei ist und `YY` die Anzahl
     der Blöcke. Die letzte Datei darf kleiner sein.

   Dabei wird kein Paket neu gebaut, und der gepostete Strom bleibt
   unberührt — die Aufteilung existiert nur auf der Platte. Ein NZB
   DARF on-demand aus den abgeleiteten IDs synthetisiert werden, wird
   aber niemals gespeichert.

### 8.1 Fehlstellen beim Streaming

Ein Segment gilt als **endgültig verloren**, wenn der Server es in allen
Generationen `0 … MAX_GEN` als nicht vorhanden meldet (430) oder der dort
gefundene Artikel unbrauchbar ist (yEnc oder CRC). Ein Transportfehler —
Verbindungsabriss, Zeitüberschreitung oder eine Serverantwort, die kein 430
ist — ist **kein** Verlust und DARF NICHT wie einer behandelt werden.

Beim Streaming DARF ein Reader die Bytes eines endgültig verlorenen
Segments als Nullen ausliefern, statt die laufende Antwort abzubrechen. Er
MUSS jede gefüllte Stelle protokollieren, SOLLTE sich das verlorene Segment
für die Sitzung merken, statt die Generationssuche bei jedem Zugriff zu
wiederholen, und MUSS abbrechen, sobald mehr als eine
implementierungsdefinierte Zahl **aufeinanderfolgender** Segmente fehlt
(Empfehlung: 4).

Beim `fetch` und beim Legacy-Export (Punkt 7) DARF NICHT gefüllt werden:
Dort entstünde eine ZIP-Datei, die vollständig aussieht und erst beim
Entpacken am AE-2-HMAC scheitert. Ein verlorenes Segment MUSS den Export
scheitern lassen.

Begründung: Der Abbruch kostet den Nutzer mehr als die Lücke. Ein Player
wiederholt den Bereich, scheitert erneut und wertet das als Dateiende — der
Film endet an der Fehlstelle. AES-CTR verschleppt keine Fehler, der Schaden
bleibt also örtlich, und der HMAC wird beim Streaming ohnehin nie geprüft
(Punkt 6). Gemessen in `docs/spike-fehlstellen.md`.

### 8.2 Zugriff als Dateisystem

Ein Reader, der die Bibliothek über eine Dateisystem-Schnittstelle (FUSE)
ausliefert, MUSS einen Read, den er nicht bedienen kann, als Fehler melden
und DARF außer am Dateiende NICHT weniger Bytes liefern als angefordert. Ein
kurzer Read ist das Zeichen für das Dateiende: Ein Player, der einen
bekommt, hört dort auf und meldet Erfolg. Das Füllen eines endgültigen
Verlusts (§8.1) ist kein Fehler und wird als Inhalt ausgeliefert.

Ein solcher Reader DARF den Inhalt vom Betriebssystem ohne Zeitgrenze
zwischenspeichern lassen: Ein Token legt jedes Byte seiner Datei fest. Der
Schlüssel dieses Zwischenspeichers MUSS sich ändern, wenn der Eintrag unter
einem Pfad durch einen anderen Token ersetzt wird. Für die unter §8.1
gefüllten Nullen gilt diese Zusicherung nicht, deshalb kann gefüllter
Inhalt im Zwischenspeicher des Betriebssystems fortbestehen, bis er
verdrängt wird oder das Dateisystem erneut eingehängt wird — auch nachdem
eine Reparatur das Segment wieder verfügbar gemacht hat.

---

## 9. Sicherheitsbetrachtungen

### 9.1 MUSS-Regeln

1. **Ein Seed = ein Upload.** Unter einem Token DARF NICHT jemals anderer
   Plaintext verschlüsselt werden — auch nicht „dieselbe Datei, neu
   remuxt“. Salt und Passwort sind deterministisch; abweichender Plaintext
   unter gleichem `K` wäre CTR-Nonce-Reuse und bricht die Vertraulichkeit
   vollständig. Der Ingest MUSS pro Lauf einen frischen Seed erzeugen, und
   zwar **nach** allen inhaltsverändernden Schritten (Remux etc.).
2. Reparierte Segmente MÜSSEN bytegleich sein (Abschnitt 6).
3. Der Token-CRC MUSS vor jeder Verwendung geprüft werden.
4. Ein Token, dessen `extension` nicht aus genau drei Bytes aus `a–z` und
   `0–9` besteht, MUSS abgelehnt werden (Abschnitt 1.2), bevor die Endung
   in einen Datei- oder Pfadnamen eingeht.
5. Ein Token DARF NICHT in Logmeldungen, Fehlertexten oder beiläufigen
   Ausgaben an den Nutzer erscheinen — weder vollständig noch in einer
   Form, aus der es sich rekonstruieren lässt. Ausgenommen ist die
   Ausgabe eines Befehls, deren Zweck die Übergabe des Tokens an seinen
   Besitzer ist. Aus dem Token folgen Passwort und voller Zugriff
   (Abschnitt 9.2, Capability-Token), und ein Log überlebt die Sitzung,
   in der es geschrieben wurde.

### 9.2 Eigenschaften und bewusste Abwägungen

- **Capability-Token:** Das Token vereint Fundort und Schlüssel. Wer den
  String besitzt, besitzt das Video — das macht Sharing trivial (ein String
  genügt), verlangt aber, Tokens wie private Schlüssel zu behandeln. Der
  `us3`-Präfix macht geleakte Tokens zudem trivial greppbar.
- **Klartext-Fingerabdruck:** ZIP-Header sind prinzipbedingt unverschlüsselt.
  Segment 0 jedes US3-Uploads beginnt mit einem identischen, maschinell
  erkennbaren Muster (`PK\x03\x04`, Methode 99, `stream.xxx`,
  AES-Extrafeld). Das gefährdet nicht die Vertraulichkeit (Known Plaintext
  bricht AES-CTR nicht), wohl aber die Unauffälligkeit — der Preis der
  7-Zip-Kompatibilität. Für den PAR2-Strom gilt dasselbe: Seine Artikel
  beginnen mit `PAR2\0PKT`-Paketen, die die Datei `stream.zip` und den
  Creator `us3` benennen. Beides folgt zwangsläufig aus der
  Standardkonformität, und keines verknüpft die beiden Ströme
  miteinander — die Message-IDs bleiben unverkettbar (Abschnitt 3).
- **Öffentlichkeit:** Alle Artikel sind für jedermann abrufbar. Die
  Vertraulichkeit hängt ausschließlich an den 256 Bit Seed-Entropie.
- **Kein Vorwärtsgeheimnis pro Datei nötig:** Jedes Archiv hat einen
  eigenen Seed; die Kompromittierung eines Tokens betrifft genau ein Video.
- **Zeitfeld:** unsigned, gültig bis 2106; rein informativ.
- **Verfügbarkeit:** Usenet-Provider übernehmen keinerlei Haftung für
  Bestand oder Vollständigkeit geposteter Inhalte und können Inhalte
  jederzeit entfernen. US3 mit PAR2 + periodischem Health-Check mildert
  Artikelverlust, ersetzt aber keine unabhängige Zweitkopie.

---

## 10. Durchgerechnetes Beispiel

Token:

```
us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGPIQ
```

Blob (55 Bytes, hex):

```
000000  01 D4 B0 32 BE BC C3 C9 88 B5 C9 7F BA 30 6B 9D
000010  80 FB 8F 83 75 BA A7 FF 3E 4B 37 0B 9F 95 1C 05
000020  BA 00 00 24 18 01 00 00 00 18 3D 7C 6A 77 01 6D
000030  6B 76 0C 26 81 8F 21
```

| Feld          | Rohwert                   | Bedeutung |
|---------------|---------------------------|-----------|
| version       | `01`                      | 1 |
| seed value    | `D4B032…951C05BA`         | 256-Bit-Zufall |
| file size     | `00 00 24 18 01 00 00 00` | 4.699.979.776 Bytes |
| creation time | `18 3D 7C 6A`             | 1786527000 = 2026-08-12 09:30:00 UTC |
| block size    | `77 01`                   | 375 ⇒ 384.000 Bytes |
| extension     | `6D 6B 76`                | `mkv` ⇒ Dateiname `stream.mkv` |
| recovery      | `0C`                      | 12 % PAR2 |
| crc-32        | `0C 26 81 8F 21`… → `21 8F 81 26` LE | `218F8126` |

Abgeleitete Werte (`K` = Blob-Bytes 0–50):

```
ZIP-Passwort : ozQ3csNcX6wgO1Mc37pkcWSRwUo75dkZVmHyoMwqQpE
AES-Salt     : BD5623602F144FB72A0FF89D978AE194

zipSize      : 4.699.979.776 + 284 = 4.699.980.060 Bytes
nSeg         : ⌈4.699.980.060 / 384.000⌉ = 12.240 Segmente
```

PAR2 (Abschnitt 7, `recovery` = 12):

```
M            : max(1, ⌈4.699.980.060 / (4096 × 384.000)⌉) = 3
par2BlockLen : 3 × 384.000 = 1.152.000 Bytes
nBlocks      : ⌈4.699.980.060 / 1.152.000⌉ = 4.080
parityBlocks : ⌈12 × 4.080 / 100⌉ = 490
indexLen     : 380 + 20 × 4.080 = 81.980 Bytes  (Name mit 17 Zeichen)
recvLen      : 68 + 1.152.000 = 1.152.068 Bytes
nGroups      : ⌈490 / 64⌉ = 8
par2Size     : 9 × 81.980 + 490 × 1.152.068 = 565.251.140 Bytes
nPar2Seg     : ⌈565.251.140 / 384.000⌉ = 1.473 Segmente

Recovery-Puffer im Writer : 490 × 1.152.000 = 538 MiB
```

Message-IDs:

```
Segment 0, gen 0 : <tenerflxp2jcdw3sst47ehsm@qfp3gwjv.net>
Segment 1, gen 0 : <h6gz6lanzkx5kcqcksektijr@tnxa4k6u.org>
Segment 2, gen 0 : <ejyx27oabacvm6w33fqflkqi@d2bpzdct.net>
Segment 1, gen 1 : <q2yzzia57qsfpckefqtkamzk@mkltmetf.org>   (Repair-Repost)
PAR2 0,    gen 0 : <hdtxxuz3eel6v64zcjxexfro@qrr5y5ix.org>
```

Alle Werte sind mit den Formeln dieser Spezifikation reproduzierbar und
eignen sich als Golden-Test-Vektoren für Implementierungen.

---

## 11. Weitergabe: NZBLNK

Ein Token allein benennt den Inhalt nicht — es trägt Größe, Blockgröße und
drei Zeichen Endung, aber keinen Titel (Abschnitt 1.1). Damit ein Empfänger
weiß, was er bekommt, wird ein US3-Inhalt als **NZBLNK-URI**
(<https://nzblnk.info/>) weitergegeben:

```
nzblnk:?t=Bergwanderung+2026&h=us3AQFTyRl_MyxolNxIdFOprr8od6hmu7TQq01UE91UsXQ4wMYtAAAAAAD_Xp5qdwFta3YKDNF8cg
```

Die Parameter folgen den Regeln eines Query-Strings nach RFC 3986; ihre
Reihenfolge ist bedeutungslos. Das Schema wird mit klassischen NZBLNK-Links
geteilt und nicht durch ein eigenes ersetzt — ein Empfänger, der beide
bedient, unterscheidet sie am Inhalt von `h`.

### 11.1 Parameter

| Parameter | | Bedeutung bei US3 |
|---|---|---|
| `h` | MUSS | Das vollständige Token, mit `us3`-Präfix. Bei klassischem NZBLNK steht hier ein Header-Fragment; bei US3 tritt das Token an dessen Stelle, weil aus ihm alle Message-IDs folgen (Abschnitt 3). |
| `t` | MUSS | Titel **ohne** Endung, im Sinne von NZBLNK ein Etikett. Die Endung kommt aus dem Token. |
| `p` | DARF | Wird gelesen und verworfen: Das Passwort ist aus dem Token abgeleitet (Abschnitt 2.2). Ein Sender SOLLTE `p` nicht setzen — es wäre redundant und legte nahe, das Token genüge nicht allein. |
| `g` | DARF | Wird gelesen und verworfen: Die Fundorte hängen an den Message-IDs, nicht an einer Gruppe (Abschnitt 3). |

Weitere Parameter MÜSSEN ignoriert statt zurückgewiesen werden.

Das Token selbst ist base64url und besteht nur aus `A-Za-z0-9-_`, braucht
also keine Prozentkodierung. Im Titel steht `+` oder `%20` für das
Leerzeichen.

### 11.2 Erkennung

Ein Empfänger erkennt einen US3-Link daran, dass `h` mit `us3` beginnt
**und** sich nach Abschnitt 9.1, Regeln 3 und 4 parsen lässt — Länge,
kanonische base64url-Kodierung, CRC, Version und Endung. Die CRC macht die Erkennung
belastbar: Ein fremdes Header-Fragment scheitert entweder schon am Präfix
oder spätestens an der Prüfsumme.

Ein Empfänger, der das Schema `nzblnk:` für sich beansprucht, SOLLTE einen
Link, dessen `h` kein gültiges US3-Token ist, unverändert an den zuvor
registrierten Handler weiterreichen, statt ihn zu verwerfen. Pro System kann
nur ein Programm ein Schema beanspruchen; wer das nicht beachtet, nimmt dem
Nutzer die klassischen Links.

### 11.3 Titel als Dateiname

Ein Sender SOLLTE `t` als schlichtes Etikett schicken — einen Titel, keinen
Pfad. Wo ein Inhalt beim Empfänger abgelegt wird, entscheidet der
Empfänger, nicht der Sender.

Ein Empfänger übernimmt `t` **unverändert** als Dateinamen und hängt die
Endung aus dem Token an. Er räumt nicht auf: Punkte, Bindestriche und
Schreibweisen bleiben, wie sie ankommen, weil jede Umformung an einer Stelle
rät, an der Raten schiefgehen kann.

```
t=Bergwanderung.2026.4K-cam2
  ⇒   Bergwanderung.2026.4K-cam2.mkv
```

Ein Empfänger DARF ein `/` im Titel als Trenner von Verzeichnisebenen
deuten. Das ist eine Freiheit für seine eigene Ablage — etwa wenn er den
Titel in seiner Kopie des Links von Hand zu `Reisen/Bergwanderung 2026/Drohnenflug
Teil 2` ändert —, keine Erwartung an den Sender. Deutet er es so, MUSS er
die Ebenen `.` und `..` verwerfen, bevor er den Titel als Pfad verwendet.

Ein Empfänger DARF Zeichen ersetzen, die sein Dateisystem nicht trägt. Ein
leerer Titel oder einer, der nach dieser Behandlung leer ist, macht den Link
ungültig.

### 11.4 Vertraulichkeit

Der Link trägt das Token im Klartext und damit den vollständigen Zugriff:
Fundort *und* Entschlüsselung (Abschnitt 9). Er ist so vertraulich wie die
Datei selbst. Ein Link gehört deshalb nicht in Suchmaschinen, Logdateien
oder öffentliche Verläufe — und ein Empfänger SOLLTE ihn nicht dorthin
weitergeben, wo er dauerhaft sichtbar bleibt.

---

## 12. Übernahme klassischer Uploads

Ein Poster DARF einen klassischen Upload — ein NZB, das ein RAR-Archiv samt
PAR2-Satz beschreibt — als US3 neu posten, ohne dass die enthaltene Datei
auf die Platte kommt. Quelle ist dann keine lokale Datei, sondern die Datei
**im Archiv**, gelesen aus den Artikeln des fremden Uploads. Das Ergebnis
ist ein gewöhnlicher US3-Upload: Token, Message-IDs, ZIP-Strom und PAR2
entstehen genau so, als läge die Datei lokal vor. Die Abschnitte 1 bis 11
gelten unverändert.

Zweck: Ein klassischer Upload hängt an fremden Artikeln und verschwindet mit
deren Retention oder Löschung. Neu gepostet steht der Inhalt unter einem
eigenen Token und wird von der eigenen Bestandsprüfung (Abschnitt 7.7) und
Reparatur (Abschnitt 6) getragen.

Über welche Schnittstelle der Auftrag kommt — etwa eine, die sich gegenüber
einer Medienverwaltung als Download-Client ausgibt —, ist nicht Gegenstand
dieser Spezifikation. Gemessen in `docs/spike-legacy-intake.md`.

Dieser Abschnitt beschreibt die Übernahme als Version 1. Eine
Implementierung, die Version 2 schreibt, übernimmt nach Abschnitt 13.11.

### 12.1 Annahme

Das Passwort eines Archivs steht im NZB als `<meta type="password">` im
`<head>` oder, nach verbreiteter Konvention, in `{{…}}` am Ende des
NZB-Dateinamens. Ein Poster MUSS beide Orte lesen; der `<meta>`-Eintrag hat
Vorrang.

Ein Poster MUSS RAR5 lesen; RAR4 DARF er unterstützen. Er MUSS ein Archiv
annehmen, dessen Köpfe und Daten verschlüsselt sind (AES-256-CBC, Schlüssel
aus PBKDF2-HMAC-SHA256 über Salt und Iterationszahl aus dem Kopf). Ein
falsches Passwort zeigt sich an der CRC des ersten entschlüsselten Kopfes.

Ein Poster MUSS ein Archiv zurückweisen, wenn die Datei komprimiert statt
gespeichert (`stored`) ist, wenn das Archiv solid ist oder wenn der
Dateikopf keine ungepackte Größe nennt. Nur gespeicherte Daten lassen sich
an beliebiger Stelle lesen, ohne alles davor zu kennen. Enthält das Archiv
mehrere Dateien, wird die größte übernommen; die übrigen DÜRFEN verworfen
werden. Ein Upload ohne Archiv — die Datei selbst, in Artikel zerlegt — ist
der Sonderfall ohne Köpfe und ohne Verschlüsselung.

Die Reihenfolge der Volumes SOLLTE aus der Volume-Nummer im Archivkopf
kommen. Dateinamen sind oft verschleiert und belegen sie nicht.

Die ungepackte Größe steht im Dateikopf des ersten Volumes, also im ersten
Artikel. Damit ist `fileSize` bekannt, bevor die Datei gelesen wird, und das
Token lässt sich vorab bilden (Abschnitt 1). Es MUSS bei der Annahme
festgelegt werden und bleibt für alle Durchläufe derselben Übernahme
dasselbe; mehrere Durchläufe sind ein Upload im Sinne von Abschnitt 9.1,
Regel 1.

### 12.2 Zuordnung der Offsets

Jedes Volume trägt einen Dateikopf, der nennt, wo die Daten dieses Volumes
beginnen und wie lang sie sind. Was dahinter folgt — ein RAR-eigener
Recovery-Record, weitere Service-Köpfe —, gehört nicht zur Datei und wird
übersprungen. Die Datenbereiche aller Volumes, in Reihenfolge aneinander
gehängt, ergeben den gepackten Strom: bei gespeicherten Daten die Datei
selbst, bei verschlüsselten ihren Ciphertext.

Die Verschlüsselung ist **ein** CBC-Strom über alle Volumes, mit dem IV aus
dem Dateikopf. Die Volume-Grenzen schneiden ihn an beliebigen Bytes, nicht
an 16-Byte-Blöcken. Entschlüsselt werden MUSS deshalb auf dem
aneinandergehängten Strom, nicht je Volume. Der wahlfreie Zugriff bleibt
erhalten: Block `k` braucht nur den Ciphertext von Block `k−1` als IV,
Block 0 den IV aus dem Kopf. Das Padding am Ende wird auf die ungepackte
Größe abgeschnitten.

Ein Datei-Offset führt so über Volume und Volume-Offset zur Artikelnummer
im NZB. Die Artikel eines Volumes sind bis auf den letzten gleich lang; die
`begin`-Angabe im yEnc-Kopf eines geholten Artikels SOLLTE gegen die
berechnete Position geprüft werden.

### 12.3 Bestandsprüfung vor dem Upload

Vor dem ersten Post SOLLTE der Poster alle Artikel der Volumes und der
PAR2-Dateien per `HEAD` prüfen. Das kostet wenig und ergibt die **bekannten
Lücken**: die fehlenden Artikel, umgerechnet in die Slices des fremden
PAR2-Satzes, die sie berühren, und die Zahl der verfügbaren
Recovery-Blöcke. Fehlende Artikel SOLLTEN zuerst bei weiteren
konfigurierten Servern gesucht werden; erst was dort ebenfalls fehlt, ist
eine Lücke.

Übersteigt die Zahl der fehlenden Slices die der verfügbaren
Recovery-Blöcke, MUSS die Übernahme scheitern, bevor etwas gepostet ist.

`HEAD` ist dabei nicht verlässlich (Abschnitt 7.7). Eine Lücke kann deshalb
auch erst im Durchlauf auftauchen (12.5).

### 12.4 Durchlauf mit Reparatursummen

Ohne bekannte Lücke ist die Übernahme ein einziger Durchlauf nach
Abschnitt 5: Jedes Byte wird einmal geladen und einmal gepostet.

Bei `m` bekannten Lücken wählt der Poster `m` Recovery-Blöcke mit den
Exponenten `e_1 … e_m` und holt sie vorab. Der Durchlauf beginnt wie ohne
Lücke und bildet nebenher für jeden gewählten Block die Summe über die
vorhandenen Slices, mit den Konstanten aus Abschnitt 7.2:

```
A_r = Σ_{i vorhanden}  const_i ^ e_r  ×  data_i
```

Am ersten Byte der Datei, das in einer Lücke liegt, **hält der Upload an**.
Der Download läuft bis zum Ende des Archivs weiter und bildet nur noch die
Summen. Danach bleibt mit `R_r − A_r = Σ_{j fehlend} const_j ^ e_r × data_j`
ein System aus `m` Gleichungen in den `m` fehlenden Slices; gelöst liefert
es deren Inhalt. Der Upload setzt an der Haltestelle wieder an und liest das
Archiv ab dort ein zweites Mal, mit den rekonstruierten Slices an den
Lücken.

Der Speicherbedarf ist `m` × Slice-Größe, nicht die Größe des Archivs. Der
zusätzliche Download ist der Teil des Archivs ab der ersten Lücke: Eine
Lücke bei 90 % kostet ein Zehntel mehr, eine bei 5 % fast einen zweiten
vollen Durchlauf.

Über die Lücke hinweg weiterzuposten ist nicht möglich: Der AE-2-HMAC
(Abschnitt 4.2) und der PAR2-Satz des neuen Uploads (Abschnitt 7) brauchen
jedes Byte, der HMAC in Reihenfolge.

Fremde PAR2-Sätze umfassen in der Regel viele Dateien. Jede Datei wird mit
Nullen auf volle Slices aufgefüllt, und die Slices sind global in der
Reihenfolge der File-IDs im Main-Paket nummeriert; diese globale Nummer
bestimmt `const_i`. Die Slices beschreiben die Volumes, also den Ciphertext;
repariert wird vor dem Entschlüsseln. Eine Implementierung MUSS das gegen
eine fremde PAR2-Implementierung prüfen.

Den RAR-eigenen Recovery-Record DARF ein Poster ungenutzt lassen: Sein
Format ist für RAR5 kaum dokumentiert, und PAR2 deckt denselben Fall ab.

### 12.5 Lücke im Durchlauf

Liefert ein Artikel im Durchlauf keinen Body, obwohl `HEAD` ihn gemeldet
hat, und hat ihn auch kein weiterer Server, ist die Lücke neu. Für sie
fehlen die Summen über den bereits gelesenen Teil. Der Upload hält an
dieser Stelle an, ein Reparaturlauf liest das gesamte Archiv erneut und
bildet die Summen für alle nun bekannten Lücken, danach setzt der Upload an
der Haltestelle fort.

Bereits gepostete Artikel bleiben gültig und werden nicht erneut gepostet:
Das Token steht seit der Annahme fest, und der Strom ist bytegleich
reproduzierbar (Abschnitte 6 und 9.1). Genau das trägt Anhalten und
Fortsetzen.

Ein Poster DARF im Durchlauf Summen für mehr Recovery-Blöcke bilden, als
bekannte Lücken bestehen. Neue Lücken bis zu dieser Zahl kosten dann keinen
Reparaturlauf über das ganze Archiv, sondern nur den zweiten Lauf ab der
ersten Lücke. Jeder zusätzliche Block kostet Rechenzeit über den ganzen
Durchlauf.

### 12.6 Scheitern

Die Übernahme scheitert, wenn das Archiv nach 12.1 nicht angenommen wird,
das Passwort fehlt oder falsch ist oder mehr Slices fehlen, als
Recovery-Blöcke vorhanden sind. Der Poster MUSS das Scheitern dem
Auftraggeber melden, damit dieser einen anderen Upload desselben Inhalts
wählen kann.

Scheitert die Übernahme, nachdem bereits gepostet wurde, bleiben die
geposteten Artikel stehen; sie lassen sich nicht zurückholen. Ohne Token
sind sie unauffindbarer Ciphertext. Der Poster SOLLTE das Token verwerfen
und DARF es NICHT als fertigen Upload führen.

---

## 13. Version 2: ein Ordner als 7z-Strom

**Stand 2026-12-12.** Das Schreiben ist in pmpwrk umgesetzt, das Lesen in
turbine; Abschnitt 13.11 ist noch Entwurf. Die Abschnitte 1 bis 12
beschreiben Version 1 und gelten für sie unverändert. Gemessen in
`docs/spike-7z.md`.

Version 1 legt genau eine Datei ab, und ihr Name im ZIP ist Klartext.
Version 2 legt **einen Ordner** ab — einen Film mit Untertiteln und NFO,
eine Staffel, ein Hörbuch aus Hunderten Dateien — und verschlüsselt auch
die Namen. Der Container ist ein **7z-Archiv**: Methode Copy mit 7zAES,
ein Folder je Datei, verschlüsselter Header. Eine einzelne Datei ist in
Version 2 ein Ordner mit einem Eintrag; ein ZIP gibt es in Version 2
nicht.

Die Versionen stehen nebeneinander: Wer Version 1 unterstützt, liest den
ZIP-Strom aus Abschnitt 4, wer Version 2 unterstützt, den 7z-Strom dieses
Abschnitts. Das Versions-Byte im Token entscheidet.

Was hier nicht genannt ist, gilt wie in Version 1: Schlüsselableitung
über `K` (Abschnitt 2.1), Message-IDs (3), Chunking und Posting (5),
Generationen (6), PAR2 (7), NZBLNK (11).

### 13.1 Token

Das Blob behält Länge und Aufbau aus Abschnitt 1.1. Drei Felder ändern
sich:

| Offset | Länge | Feld        | In Version 2 |
|-------:|------:|-------------|--------------|
| 0      | 1     | version     | `2` |
| 33     | 8     | stream size | uint64 LE: Länge des 7z-Stroms in Bytes (`streamSize`, 13.5) — nicht mehr die Größe einer Datei |
| 47     | 3     | reserved    | drei Null-Bytes; ein Reader MUSS jedes andere Token ablehnen |

Die Größe steht vor dem ersten gelesenen Inhaltsbyte fest (13.5), das
Token also wie in Version 1 schon vor dem Upload.

Das Token beschreibt den Inhalt nicht mehr: Wie viele Dateien der Ordner
hat und wie sie heißen, steht allein im verschlüsselten Header des
Archivs. Eine Endung gibt es im Token nicht; der MIME-Type einer Datei
folgt aus ihrem Namen im Archiv.

### 13.2 Ableitungen

Zusätzlich zur Tabelle in Abschnitt 2.2, mit demselben `H`:

| Zweck               | Kontext (ASCII, exakte Bytes) | Ergebnis |
|---------------------|-------------------------------|----------|
| 7zAES-Salt          | `us3/salt`                    | erste 16 Bytes |
| IV der Datei `k`    | `us3/iv` ‖ LE64(k)            | erste 16 Bytes |
| IV des Headers      | `us3/hiv`                     | erste 16 Bytes |

`k` zählt die Dateien **mit Inhalt** in der Reihenfolge des Archivs
(13.3), ab 0. Passwort, Message-IDs und Artikelname werden wie in
Version 1 abgeleitet; da `K` die Version enthält, sind alle Werte von
denen eines v1-Tokens mit gleichem Seed verschieden.

Der AES-Schlüssel folgt der 7zAES-Vorschrift mit `2^19` Runden:

```
key = SHA-256( für c = 0 … 2^19 − 1 aneinandergehängt:
               salt ‖ UTF-16LE(password) ‖ LE64(c) )
```

Ein Schlüssel gilt für das ganze Archiv. Der Reader berechnet ihn ohne
Netzwerkzugriff. Die Rundenzahl ist der Standard von 7-Zip; bei 256 Bit
Entropie im Passwort trägt sie nichts zur Sicherheit bei und kostet
einmal je Archiv einen Sekundenbruchteil.

### 13.3 Einträge

Ein Eintrag ist eine **reguläre Datei** oder ein **leeres Verzeichnis**.
Nichtleere Verzeichnisse bekommen keinen eigenen Eintrag; sie ergeben
sich aus den Pfaden. Symbolische Links und Sonderdateien nimmt ein
Writer nicht auf und meldet das. Er DARF außerdem versteckte Namen (die
mit einem Punkt beginnen) auslassen und SOLLTE melden, was er ausgelassen
hat: Solche Namen sind Überbleibsel von Dateimanagern und
Kopierwerkzeugen. Einen Ordner, der noch eine unfertige Datei enthält,
SOLLTE ein Writer nicht hochladen.

- **Pfad:** relativ zum hochgeladenen Ordner, der selbst nicht Teil des
  Pfads ist; Ebenen durch `/` getrennt, Unicode in Normalform NFC. Keine
  leere Ebene, kein `.` oder `..`, kein führendes `/`, kein `\`, kein
  Steuerzeichen (U+0000 bis U+001F, U+007F bis U+009F); keine Ebene ist
  länger als 255 Bytes in UTF-8. Dateisysteme und WebDAV-Clients nehmen
  solche Namen nicht an, der Ordner ließe sich weder einhängen noch
  entpacken. Ein Writer MUSS einen Ordner ablehnen, in dem zwei Einträge nach
  der Normalisierung denselben Pfad haben, und SOLLTE einen ablehnen, in
  dem sich zwei Einträge, oder ein Eintrag und eine Ebene eines anderen
  Pfads, nur in Groß- und Kleinschreibung unterscheiden. Ein Reader MUSS
  ein Archiv ablehnen, das gegen die Pfadregeln dieses Punkts verstößt,
  zwei Einträge mit demselben Pfad hat oder nicht der Reihenfolge des
  nächsten Punkts folgt, bevor ein Pfad in einen Dateinamen eingeht; die
  Regel zur Groß- und Kleinschreibung bindet ihn nicht.
- **Reihenfolge:** aufsteigend nach Größe, bei gleicher Größe nach den
  UTF-8-Bytes des Pfads; ein leeres Verzeichnis zählt mit Größe 0. Kleine
  Dateien — Untertitel, NFO — liegen damit vorn und kommen mit dem ersten
  Artikel.
- **Mindestens eine** Datei mit Inhalt. Höchstens 65.535 Einträge. Der
  Header (13.4) ist höchstens 64 MiB lang (`hLen ≤ 67.108.864`); ein
  Writer MUSS einen Ordner ablehnen, dessen Header länger würde.
- **Keine Zeitstempel, keine Attribute.** Die Änderungszeit einer Datei
  kann sich ändern, ohne dass ihr Inhalt es tut; stünde sie im Archiv,
  ließe sich ein Segment danach nicht mehr bytegleich nachposten
  (Abschnitt 9.1, Regel 2). Entpackte Dateien tragen den Zeitpunkt des
  Entpackens.

Eine einzelne Datei wird als Ordner mit diesem einen Eintrag abgelegt;
ihr Pfad ist ihr Dateiname.

### 13.4 Aufbau des Stroms

```
[Start-Header]                        32 Bytes, Klartext
[Datei 0:  AES-256-CBC]               pad16(size_0) Bytes
[Datei 1:  AES-256-CBC]               pad16(size_1) Bytes
 …
[Header:   AES-256-CBC]               pad16(hLen) Bytes
[Zeiger]                              ptrLen Bytes, Klartext
```

`pad16(x)` rundet auf das nächste Vielfache von 16 auf. Jede Datei und
der Header werden mit Null-Bytes auf 16 aufgefüllt und mit dem
Archivschlüssel und ihrem eigenen IV (13.2) in AES-256-CBC verschlüsselt.
Leere Dateien und Verzeichnisse belegen keine Bytes im Strom.

Der Start-Header ist 32 Bytes lang und jeder Abschnitt danach ein
Vielfaches von 16: Wie in Version 1 fallen Artikel- und AES-Blockgrenzen
zusammen (Abschnitt 1.2, block size).

**Zahlen** (`N(v)`) sind nach 7z kodiert und MÜSSEN die kürzeste Form
haben: Für das kleinste `e` von 0 bis 7 mit `v < 2^(7·(e+1))` ist das
erste Byte `((0xFF << (8−e)) & 0xFF) | (v >> 8e)`, gefolgt von den
unteren `e` Bytes von `v` in Little Endian; größere Werte sind `0xFF`
und acht Bytes. Ein Wert unter 128 ist also ein Byte.

**Start-Header:**

```
37 7A BC AF 27 1C        Signatur
00 04                    Formatversion
CRC-32 (LE)              über die folgenden 20 Bytes
LE64(dataLen + pad16(hLen))   Abstand des Zeigers von Byte 32
LE64(ptrLen)
CRC-32 (LE)              über den Zeiger
```

**Folder** — 41 Bytes, ein Coder 7zAES mit 16 Bytes Salt und 16 Bytes IV:

```
folder(iv) = 01 24 06 F1 07 01 22 D3 FF ‖ salt ‖ iv
```

**Header** (vor der Verschlüsselung), mit `n` Dateien mit Inhalt und `m`
Einträgen:

```
01                                     Header
04                                     Streams
  06  N(0)  N(n)                       Pack-Info
  09  n × N(pad16(size_k))
  00
  07  0B  N(n)  00                     Folder
      n × folder(IV_k)
  0C  n × N(size_k)                    entpackte Größen
  0A  01  n × CRC-32(Datei k) (LE)     Prüfsummen über den Klartext
  00
  08  00                               SubStreamsInfo, leer
  00
05  N(m)                               Einträge
  0E  N(len)  Bitvektor                Einträge ohne Strom      ┐ nur wenn es
  0F  N(len)  Bitvektor                davon: leere Dateien     ┘ solche gibt
  11  N(len)  00  Namen                UTF-16LE, je mit 00 00 beendet
  00
00
```

Bitvektoren laufen vom höchstwertigen Bit an und sind auf ganze Bytes
mit Nullen aufgefüllt. Der Vektor unter `0E` hat ein Bit je Eintrag, der
unter `0F` eines je Eintrag ohne Strom; dort steht 1 für eine leere
Datei, 0 für ein Verzeichnis. `len` ist die Länge der folgenden Daten in
Bytes, bei den Namen einschließlich des Bytes `00` davor.

**Zeiger** (in 7z: der *Encoded Header*):

```
17
06  N(dataLen)  01
09  N(pad16(hLen))
00
07  0B  01  00  folder(IV_header)
0C  N(hLen)
00
00
```

Verbindliche Regeln:

- Der Strom enthält nichts außer dem hier Genannten: keine Zeitstempel,
  keine Attribute, keine Archiveigenschaften, keine Füllfelder, keine
  Kompression, kein Folder mit mehr als einer Datei.
- **Der Zeiger DARF KEINE Prüfsumme über den Header tragen.** Der Header
  enthält die CRCs der Dateien; eine Prüfsumme darüber machte den Zeiger
  und über dessen CRC den Start-Header vom Inhalt abhängig, und Segment 0
  ließe sich erst nach dem letzten Byte der Quelle schreiben. 7-Zip
  öffnet ein Archiv ohne sie.
- Ein Writer MUSS abbrechen, wenn eine Datei beim Lesen eine andere Länge
  hat als bei der Bestandsaufnahme. Das Layout steht dann schon fest und
  ist teilweise gepostet.
- Die leere SubStreamsInfo (`08 00`) ist Pflicht: Ohne sie prüft 7-Zip
  die CRCs der Dateien nicht, und eine beschädigte oder falsch
  entschlüsselte Datei würde ohne Fehler entpackt (gemessen mit `7zz`).

### 13.5 Größenformel

```
dataLen    = Σ pad16(size_k)                    über alle Dateien mit Inhalt
hLen       = Länge des Headers nach 13.4
ptrLen     = 53 + |N(dataLen)| + |N(pad16(hLen))| + |N(hLen)|
streamSize = 32 + dataLen + pad16(hLen) + ptrLen
nSeg       = ⌈ streamSize / blockLen ⌉
fileOff(k) = 32 + Σ pad16(size_j)  für j < k    # Strom-Offset der Datei k
```

`|N(v)|` ist die Länge der Kodierung von `v`. Alle Größen hängen nur von
Pfaden und Dateigrößen ab. **Start-Header und Zeiger stehen damit fest,
bevor die erste Datei geöffnet wird**; vom Inhalt hängen allein die
Chiffrate und die CRCs im Header ab, und die liegen hinter den Daten.
Der Durchlauf aus Version 1 bleibt: jede Datei wird einmal gelesen,
jeder Artikel einmal gepostet, PAR2 rechnet nebenher.

### 13.6 Posting, PAR2, NZB

- Der Dateiname im yEnc-Kopf, im PAR2-Set und im Legacy-Export ist der
  abgeleitete Artikelname plus **`.7z`**.
- PAR2 läuft über den 7z-Strom der Länge `streamSize`; Abschnitt 7 gilt
  mit `streamSize` an der Stelle von `zipSize`. Die File-ID braucht die
  ersten 16.384 Bytes des Stroms (7.3) — Start-Header und der Anfang der
  Daten, so früh bekannt wie in Version 1.
- Ein NZB nennt die Datei `<name>.7z` und DARF das Passwort als
  `<meta type="password">` tragen. Ein klassischer Downloader prüft,
  repariert und entpackt damit ohne Zutun (gemessen mit SABnzbd und NZBGet).

### 13.7 Verzeichnissegmente in zwei Generationen

**Verzeichnissegmente** sind Segment 0 und jedes Segment, das Bytes des
Headers oder des Zeigers trägt — also alle Segmente ab
`(32 + dataLen) div blockLen`. Ohne sie lässt sich der Ordner nicht
öffnen (13.9).

- Ein Writer MUSS jedes Verzeichnissegment beim Erst-Upload **zweimal**
  posten: unter `gen = 0` und unter `gen = 1`, mit bytegleichem Inhalt.
  Alle übrigen Segmente und der PAR2-Strom beginnen wie in Abschnitt 6
  allein mit `gen = 0`.
- Für den Reader ändert sich nichts: Die Generationssuche aus Abschnitt 6
  findet die zweite Kopie, wenn die erste fehlt.
- Eine Bestandsprüfung SOLLTE bei Verzeichnissegmenten beide Kopien
  prüfen und eine verlorene unter der nächsten freien Generation
  ersetzen. Für ein Verzeichnissegment liegt die nächste freie Generation
  nie unter 2: `gen = 0` und `gen = 1` hat der Erst-Upload belegt, und ein
  Peer kann den Artikel noch halten, auch wenn der geprüfte Server ihn
  nicht mehr kennt (Abschnitt 6). Solange eine Kopie lesbar ist, genügt
  dafür deren Inhalt — weder die Quelle noch PAR2 werden gebraucht.
- Ein NZB nennt weiterhin nur `gen = 0`. Ein klassischer Downloader lädt
  ohnehin alles und repariert über PAR2.

### 13.8 Reader

1. Token parsen, CRC und Version prüfen, `K` bilden; Passwort, Salt und
   Schlüssel lokal berechnen. `nSeg` aus `streamSize`.
2. **Segment 0 und das letzte Segment** holen, parallel. Start-Header
   prüfen: Signatur, CRC, und `32 + Abstand + ptrLen = streamSize`.
3. Zeiger lesen, CRC prüfen. Er MUSS genau die Gestalt aus 13.4 haben
   und Salt, Rundenzahl und Header-IV aus 13.2 nennen; sonst ist das
   Archiv nicht das, was das Token beschreibt, und wird abgelehnt. Nennt
   er einen Header von mehr als 64 MiB (13.3), MUSS der Reader ihn
   ablehnen, bevor er den Header holt.
4. Header holen — er liegt unmittelbar vor dem Zeiger, bei vielen
   Einträgen über mehr als ein Segment —, entschlüsseln und lesen. Der
   Reader MUSS ihn als nicht vertrauenswürdige Eingabe behandeln: jede
   Länge gegen `hLen` prüfen, die Gestalt aus 13.4 verlangen, die Pfade
   nach 13.3 prüfen — auch, dass die Einträge in der Reihenfolge aus 13.3
   stehen und kein Eintrag zugleich eine Ebene eines anderen Pfads ist —,
   und verlangen, dass `Σ pad16(size_k) = dataLen`.
   Ein falsches Passwort zeigt sich erst hier; 7z kennt keinen Prüfwert.
5. Das Verzeichnis ist damit vollständig; `fileOff(k)` folgt aus 13.5.
   Ein Reader SOLLTE es je Token aufbewahren — ein Token legt es für
   immer fest. Wo es aufbewahrt wird, ist der Implementierung
   überlassen; die Referenzimplementierung hält es im Speicher, nicht auf
   der Platte.
6. Range-Request `[a, b]` auf die Datei `k`:

   ```
   b0  = a div 16
   c0  = fileOff(k) + 16·b0              # erster benötigter Chiffreblock
   iv  = b0 = 0 ?  IV_k  :  Strom[c0 − 16, c0)
   ```

   Strom-Bytes `[c0, fileOff(k) + 16·(b div 16 + 1))` holen, mit `iv` in
   CBC entschlüsseln, auf `[a, b]` zuschneiden. Der Vorgängerblock kostet
   nur dann einen weiteren Artikel, wenn `c0` auf einer Segmentgrenze
   liegt.
7. Read-Ahead und Cache wie in Abschnitt 8, Punkt 6.
8. Legacy-Export wie Abschnitt 8, Punkt 7, als `<name>.7z`.

Ein Reader bietet ein v2-Token als **Verzeichnis** an, auch wenn es nur
einen Eintrag hat. Bei NZBLNK (Abschnitt 11) ist `t` der Name dieses
Verzeichnisses; eine Endung wird nicht angehängt, und Regel 4 aus
Abschnitt 9.1 entfällt zugunsten des Felds `reserved` (13.1).

### 13.9 Fehlstellen

Abschnitt 8.1 gilt für die Daten der Dateien mit einer Abweichung: CBC
verschleppt einen Fehler um einen Block. Füllt ein Reader ein verlorenes
Segment mit Nullen, sind zusätzlich die ersten 16 Bytes des folgenden
Segments unbrauchbar.

Für Start-Header, Header und Zeiger gibt es kein Füllen. Ein Segment,
das auch nur ein Byte davon trägt, wird als Ganzes nicht gefüllt, die
Dateidaten darin eingeschlossen. Start-Header und Zeiger sind aus dem
Verzeichnis ableitbar, der Header nicht: Er trägt Namen und Prüfsummen. Fehlt ein Verzeichnissegment in allen
Generationen, lässt sich der Ordner nicht öffnen, bis es repariert ist.

### 13.10 Bewusste Abwägungen

- **Das Verzeichnis liegt doppelt, der Rest nicht** (13.7). Ein
  verlorener Datenartikel ist ein Loch im Film; ein verlorenes
  Verzeichnissegment wäre ein Ordner, der sich nicht öffnen lässt. PAR2
  hilft einem streamenden Reader dort nicht, weil die Reparatur den
  ganzen Strom verlangt (7.5). Die zweite Kopie nutzt die Generationen,
  die es ohnehin gibt, und kostet zwei bis wenige Artikel. Sie schützt
  vor dem Verlust einzelner Artikel, nicht vor einem Ausfall, der beide
  Kopien trifft — beide werden zur selben Zeit beim selben Anbieter
  gepostet. Für diese Segmente bleibt eine Generation weniger bis
  `MAX_GEN`.
- **Die Reihenfolge folgt der Größe, nicht dem Namen** (13.3). Kapitel
  eines Hörbuchs oder Folgen einer Staffel liegen dadurch nicht
  hintereinander im Strom, und ein Read-Ahead über das Dateiende hinaus
  trifft nicht die nächste Folge. Eine zweistufige Regel — kleine Dateien
  vorn, der Rest nach Pfad — hätte das behoben und wurde der Einfachheit
  halber verworfen.
- **Zwei Artikel vor dem ersten Byte.** Version 1 liefert aus dem Token
  allein; Version 2 braucht das Verzeichnis. Das ist der Preis dafür,
  dass das Token gleich lang bleibt und der Ordner beliebig viele
  Einträge haben kann.
- **Kein Prüfwert für das Passwort und keine Prüfsumme über den Header**
  (13.4). Ein beschädigter oder fremder Header fällt erst beim Lesen
  auf, deshalb die Prüfungen in 13.8, Punkt 4.
- **Klartext-Fingerabdruck:** Segment 0 beginnt mit der 7z-Signatur, das
  letzte Segment endet mit dem Zeiger, der Salt und Header-IV nennt.
  Beide Werte sind je Upload einmalig und verknüpfen keine zwei Artikel.
  Namen, Größen und Zahl der Dateien sind nicht sichtbar; sichtbar ist
  allein die Gesamtgröße.
- **Ein Seed = ein Upload** (Abschnitt 9.1, Regel 1) gilt unverändert.
  Unter gleichem Schlüssel und IV verriete CBC gemeinsame Anfänge zweier
  Klartexte.

### 13.11 Übernahme klassischer Uploads (Entwurf)

**Entwurf.** Dieser Abschnitt ist noch nicht umgesetzt.

Eine Übernahme nach Abschnitt 12 erzeugt **Version 2** und nimmt **alle**
Dateien des Archivs mit, nicht nur die größte. Abschnitt 12 gilt mit
diesen Abweichungen:

**Annahme (zu 12.1).** Die Einträge des Ordners sind die Dateien und
leeren Verzeichnisse des Archivs, mit ihren Pfaden aus den Dateiköpfen.
Die Pfade unterliegen 13.3; ein Poster normalisiert sie und MUSS ein
Archiv zurückweisen, dessen Pfade danach eine Regel verletzen. Die
Bedingungen aus 12.1 gelten für **jede** Datei: Ist eine komprimiert,
ist das Archiv solid oder fehlt einer Datei die ungepackte Größe, MUSS
der Poster das Archiv zurückweisen. Dateien stillschweigend auszulassen
ergäbe einen Ordner, der vollständig aussieht und es nicht ist. Bei
einem Upload ohne Archiv sind die Dateien des NZB selbst die Einträge,
ohne die PAR2-Dateien.

**Alle Köpfe vor dem Token.** `streamSize` hängt von den Pfaden und
Größen aller Einträge ab (13.5). Der Poster MUSS deshalb vor der Annahme
die Köpfe **aller** Dateien lesen, nicht nur den ersten. In RAR steht
jeder Dateikopf vor den Daten seiner Datei; der Poster folgt ihnen von
Kopf zu Kopf und holt dafür je Datei etwa einen Artikel. Er DARF
stattdessen einen Quick-Open-Record am Ende des Archivs lesen, wenn es
einen hat. Erst danach stehen Token und Layout fest; beide bleiben für
alle Durchläufe der Übernahme dieselben.

**Zuordnung der Offsets (zu 12.2).** Jede Datei ist ein eigener
zusammenhängender Bereich des gepackten Stroms und, bei verschlüsselten
Archiven, ein eigener CBC-Strom mit dem IV aus ihrem Kopf. 12.2 gilt je
Datei.

**Reihenfolge des Durchlaufs (zu 12.4).** Der 7z-Strom ordnet die
Dateien nach 13.3, das Archiv ordnet sie anders. Der Poster liest die
Dateien deshalb in der Reihenfolge des 7z-Stroms und springt dafür im
Archiv; innerhalb einer Datei liest er fortlaufend. Weiterhin wird jedes
Byte einer Datei einmal geladen und einmal gepostet.

**Reparatursummen (zu 12.4 und 12.5).** Die Summen `A_r` sind von der
Lesereihenfolge unabhängig. Sie umfassen aber die ganzen Slices des
fremden Satzes, also auch Bytes, die zu keiner Datei gehören — Köpfe und
RAR-eigene Recovery-Records. Bei bekannten Lücken lädt der Poster diese
Bytes zusätzlich. Der Upload hält am ersten Byte des **7z-Stroms** an,
das in einer Lücke liegt; der Download bildet die Summen über den Rest
des Archivs zu Ende, und der Upload setzt an der Haltestelle fort. Über
die Lücke hinweg weiterzuposten ist auch hier nicht möglich: Die CRC der
Datei und ihr CBC-Strom brauchen jedes Byte in Reihenfolge, der PAR2-Satz
des neuen Uploads jedes Byte.

Das Ergebnis ist ein gewöhnlicher v2-Upload, mit den Verzeichnissegmenten
in zwei Generationen (13.7).
