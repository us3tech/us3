<!-- Übernommen aus room_ws_share; die Originalfassung ist deutsch und
     bleibt es. Was hier steht, gilt für die Weboberfläche von pmpwrk
     (internal/pumpwerk/api/web). -->

# Dunkles Design-System

Ein vollständiges, abhängigkeitsfreies Design-System für Web-Oberflächen.
Reines CSS — kein Framework, kein Build-Schritt, keine externen Aufrufe.

Diese Datei ist die alleinige Quelle. Wer eine Komponente braucht, die
hier steht, übernimmt sie, statt sie neu zu erfinden. Wer eine braucht,
die fehlt, baut sie nach Abschnitt 13 aus den vorhandenen Tokens und
Rezepten — nicht aus frei gewählten Werten.

---

## 1. Benutzung

**Ein neues Projekt aufsetzen:**

1. Den `:root`-Block aus Abschnitt 4 vollständig übernehmen.
2. Das Seitengerüst aus Abschnitt 12.1 übernehmen.
3. Die gebrauchten Komponenten aus Abschnitt 12 kopieren.
4. Abschnitt 14 (Pflichten) abarbeiten, bevor etwas als fertig gilt.

**Regeln, die immer gelten:**

- Jeder Farb-, Radius-, Abstands- und Schattenwert kommt aus einem Token.
  Ein roher Hex-Wert in einer Komponentenregel ist ein Fehler.
- Schriftgrößen sind relativ (`em`), nie absolut (`px`).
- Tiefe entsteht ausschließlich über die vier Schatten-Rezepte aus
  Abschnitt 7. Keine frei erfundenen `box-shadow`-Werte.
- Sichtbarkeit wird über `.is-hidden` geschaltet, nicht über Inline-Stile.
- Jedes bedienbare Element braucht einen `:focus-visible`-Zustand.

**Dateiaufteilung**, eine Datei je Bereich, `tokens.css` immer zuerst:

```html
<link rel="stylesheet" href="css/fonts.css" />
<link rel="stylesheet" href="css/tokens.css" />
<link rel="stylesheet" href="css/base.css" />
<link rel="stylesheet" href="css/buttons.css" />
<link rel="stylesheet" href="css/surfaces.css" />
<link rel="stylesheet" href="css/controls.css" />
<link rel="stylesheet" href="css/feedback.css" />
```

---

## 2. Charakter

Dunkel, leicht blaustichig, **plastisch**. Das System kennt drei Ebenen
von Material:

| Ebene | Wirkung | Beispiele |
|---|---|---|
| **Erhaben** | steht hervor, will gedrückt werden | Schaltflächen |
| **Eingelassen** | liegt vertieft, zeigt an | Medienflächen, Eingabefelder, Fortschritt |
| **Schwebend** | liegt über allem, halbtransparent | Panels, Dialoge, Meldungen |

Der Eindruck entsteht nicht durch einen Schatten, sondern durch ein Paar
gegenläufiger Lichtkanten (Abschnitt 7). Über der Grundfläche liegt eine
feine prozedurale Rauschtextur, die dem flachen Ton Materialität gibt.

Zurückhaltung ist Teil des Systems: kurze Übergänge, nichts federt, keine
warmen Farben außer in Warnungen.

---

## 3. Farbsystem

### Flächen

| Token | Wert | Rolle |
|---|---|---|
| `--color-bg` | `#484d5d` | Seitengrund, blaugrau, trägt die Rauschtextur |
| `--color-surface` | `#1e2028` | Panel-Grundton, opak |
| `--color-surface-rgb` | `30, 32, 40` | derselbe Ton für Deckkraft-Varianten |
| `--color-surface-sunken` | `#06070a` | vertiefte Fläche |
| `--color-surface-field` | `#272a3b` | beschreibbares Feld, heller als vertieft |
| `--color-void` | `#000` | Medienhintergrund, echtes Schwarz |

`--color-surface` und `--color-surface-rgb` tragen denselben Ton in zwei
Schreibweisen. Das Tripel wird gebraucht, wo Deckkraft variiert:

```css
background-color: rgba(var(--color-surface-rgb), 0.75);
```

### Schrift

| Token | Wert | Rolle |
|---|---|---|
| `--color-text-body` | `#e2e2e4` | Fließtext auf dem Seitengrund |
| `--color-text` | `#eee` | Text auf dunklen Flächen |
| `--color-text-strong` | `#fff` | Überschriften, wo Nachdruck nötig ist |
| `--color-text-muted` | `rgba(255, 255, 255, 0.6)` | Beschriftungen, Nebeninformation |
| `--color-text-dim` | `rgba(255, 255, 255, 0.5)` | Zeitstempel, tiefste Stufe |
| `--color-text-danger` | `#ff9b8a` | Fehlerzeile |

Drei Weißstufen, bewusst getrennt: 0,6 für Beschriftungen, 0,5 für das,
was ganz zurücktritt, 0,7 (`--color-text-secondary`) für Statuszeilen, die
noch gelesen werden sollen. Mehr Stufen braucht es nicht — wer eine vierte
erfindet, verwässert die Hierarchie.

| Token | Wert | Rolle |
|---|---|---|
| `--color-text-secondary` | `rgba(255, 255, 255, 0.7)` | Statuszeile |

### Aktion

Drei Rollen, jede mit vier Werten nach demselben Muster: Grundton →
**heller** bei Hover → **dunkler** bei Aktiv → deutlich dunklerer Rahmen.

| Rolle | Grund | Hover | Aktiv | Rahmen |
|---|---|---|---|---|
| neutral | `#3d4555` | `#4a5166` | `#333844` | `#1a1d24` |
| bestätigend | `#166f16` | `#1d861d` | `#0f580f` | `#072907` |
| abweisend | `#8d1d1d` | `#a42424` | `#6e1717` | `#3a0c0c` |

### Akzente

| Token | Wert | Rolle |
|---|---|---|
| `--color-accent-positive` | `#8bb324` | Grüngelb: Verläufe, Messwertlinien |
| `--color-accent-warm` | `#e2a63c` | Orange: Anfang von Fortschrittsverläufen |
| `--color-warn-bg` | `rgba(245, 158, 11, 0.2)` | Warnfläche |
| `--color-warn-border` | `rgba(251, 191, 36, 0.4)` | Warnrahmen |
| `--color-warn-text` | `#fcd34d` | Warntext |

Die Ambertöne sind die **einzigen warmen Farben** im System. Sie gehören
ausschließlich in Warnungen; werden sie dekorativ benutzt, verlieren sie
ihre Signalwirkung.

### Rahmen und Verschleierung

| Token | Wert | Rolle |
|---|---|---|
| `--border-subtle` | `1px solid rgba(255, 255, 255, 0.08)` | Panel-Kante, Trennlinie |
| `--border-hairline` | `1px solid var(--color-void)` | Kante vertiefter Flächen |
| `--border-faint` | `rgba(255, 255, 255, 0.12)` | Ruhezustand anklickbarer Bilder |
| `--border-medium` | `rgba(255, 255, 255, 0.15)` | Knopf auf Bildgrund |
| `--border-strong` | `rgba(255, 255, 255, 0.4)` | derselbe Rahmen bei Hover |
| `--scrollbar-thumb` | `rgba(255, 255, 255, 0.25)` | Scrollbalken |

| Token | Wert | Rolle |
|---|---|---|
| `--scrim-soft` | `rgba(0, 0, 0, 0.55)` | Knopf über Bildinhalt |
| `--scrim-backdrop` | `rgba(0, 0, 0, 0.6)` | Dialog-Hintergrund |
| `--scrim-medium` | `rgba(0, 0, 0, 0.65)` | Verlauf unter Bildaktionen |
| `--scrim-hover` | `rgba(0, 0, 0, 0.8)` | Knopf über Bildinhalt bei Hover |
| `--scrim-strong` | `rgba(0, 0, 0, 0.85)` | Vollbild-Betrachter |

### Kategorien

Wo mehrere Beteiligte oder Datenreihen auseinandergehalten werden müssen,
eine feste Palette von sechs Tönen — kräftig genug, um über beliebigem
Bildinhalt zu bestehen:

```js
const PALETTE = ['#ff6b6b', '#4dabf7', '#82c91e', '#f59f00', '#e64980', '#22b8cf'];
//                 rot        blau       grün       orange     pink       cyan
```

Zuteilung stabil über einen Hash, damit dieselbe Kennung überall dieselbe
Farbe bekommt — nicht über die Reihenfolge des Auftretens:

```js
function hashString(value) {
  let hash = 0;
  for (let i = 0; i < value.length; i += 1) {
    hash = (hash * 31 + value.charCodeAt(i)) >>> 0;
  }
  return hash;
}

const colorFor = (id) => PALETTE[hashString(id) % PALETTE.length];
```

### Fokus

| Token | Wert |
|---|---|
| `--focus-ring` | `0 0 10px #7dc8ff40` |

Ein blauer Schein, der `outline` ersetzt. Er wird **an den vorhandenen
Schatten angehängt**, nie statt seiner — sonst verliert das Element beim
Fokussieren seine Plastizität:

```css
.btn:focus-visible {
  outline: none;
  box-shadow: var(--shadow-raised), var(--focus-ring);
}
```

---

## 4. Der vollständige Token-Block

Zum unveränderten Übernehmen nach `css/tokens.css`:

```css
:root {
  color-scheme: dark;

  /* Flächen */
  --color-bg: #484d5d;
  --color-surface: #1e2028;
  --color-surface-rgb: 30, 32, 40;
  --color-surface-sunken: #06070a;
  --color-surface-field: #272a3b;
  --color-void: #000;

  /* Schrift */
  --color-text-body: #e2e2e4;
  --color-text: #eee;
  --color-text-strong: #fff;
  --color-text-secondary: rgba(255, 255, 255, 0.7);
  --color-text-muted: rgba(255, 255, 255, 0.6);
  --color-text-dim: rgba(255, 255, 255, 0.5);
  --color-text-danger: #ff9b8a;
  --color-placeholder: #ffffff80;

  /* Aktion */
  --color-action: #3d4555;
  --color-action-hover: #4a5166;
  --color-action-active: #333844;
  --color-action-border: #1a1d24;

  --color-confirm: #166f16;
  --color-confirm-hover: #1d861d;
  --color-confirm-active: #0f580f;
  --color-confirm-border: #072907;

  --color-cancel: #8d1d1d;
  --color-cancel-hover: #a42424;
  --color-cancel-active: #6e1717;
  --color-cancel-border: #3a0c0c;

  /* Akzente */
  --color-accent-positive: #8bb324;
  --color-accent-warm: #e2a63c;
  --color-warn-bg: rgba(245, 158, 11, 0.2);
  --color-warn-border: rgba(251, 191, 36, 0.4);
  --color-warn-text: #fcd34d;

  /* Kanten */
  --border-subtle: 1px solid rgba(255, 255, 255, 0.08);
  --border-hairline: 1px solid #000;
  --border-faint: rgba(255, 255, 255, 0.12);
  --border-medium: rgba(255, 255, 255, 0.15);
  --border-strong: rgba(255, 255, 255, 0.4);
  --scrollbar-thumb: rgba(255, 255, 255, 0.25);

  /* Verschleierung */
  --scrim-soft: rgba(0, 0, 0, 0.55);
  --scrim-backdrop: rgba(0, 0, 0, 0.6);
  --scrim-medium: rgba(0, 0, 0, 0.65);
  --scrim-hover: rgba(0, 0, 0, 0.8);
  --scrim-strong: rgba(0, 0, 0, 0.85);

  /* Tiefe */
  --shadow-raised:
    inset 0 1px 1px #ffffff26,
    inset 0 0 5px #ffffff0d,
    0 0 5px #00001980,
    0 5px 10px #0000194d;
  --shadow-pressed:
    0 1px 1px #ffffff1a,
    inset 0 0 5px #0006,
    inset 0 5px 10px #0003;
  --shadow-sunken:
    1px 1px 1px #ffffff1a,
    0 0 5px #ffffff0d,
    inset 0 0 5px #00000080,
    inset 5px 5px 10px #0000004d;
  --shadow-panel:
    0 8px 24px rgba(0, 0, 0, 0.35),
    0 2px 6px rgba(0, 0, 0, 0.25);
  --shadow-lifted: 0 8px 24px rgba(0, 0, 0, 0.5);
  --focus-ring: 0 0 10px #7dc8ff40;

  /* Radien */
  --radius-xs: 3px;
  --radius-sm: 4px;
  --radius-ms: 5px;
  --radius-md: 6px;
  --radius-lg: 8px;
  --radius-xl: 10px;
  --radius-round: 50%;

  /* Abstände */
  --space-1: 4px;
  --space-2: 8px;
  --space-3: 12px;
  --space-4: 16px;
  --space-5: 20px;
  --space-6: 24px;
  --space-8: 32px;

  /* Ebenen */
  --z-overlay: 10;
  --z-toast: 20;
  --z-modal: 100;
  --z-lightbox: 110;

  /* Bewegung */
  --duration-fast: .15s;
  --duration-base: .25s;
  --duration-slow: .4s;
  --duration-spin: .8s;
  --ease: ease;

  /* Schrift */
  --font-sans: 'Droid Sans', system-ui, -apple-system, 'Segoe UI', sans-serif;
  --font-mono: ui-monospace, SFMono-Regular, Menlo, monospace;
}
```

---

## 5. Typografie

**Eine humanistische Grotesk mit offenen Punzen**, in zwei Schnitten:
400 und 700. Kein dritter Schnitt, keine Kursive — das System kommt ohne
aus, und jeder weitere Schnitt kostet Ladezeit.

Die Referenzschrift ist **Droid Sans** (Apache 2.0, frei verwendbar und
weitergebbar). Sie wird **selbst gehostet**, nie von einem fremden Server
geladen:

```css
@font-face {
  font-family: 'Droid Sans';
  font-style: normal;
  font-weight: 400;
  font-display: swap;
  src: url('../fonts/droidsans-regular.woff2') format('woff2');
}
@font-face {
  font-family: 'Droid Sans';
  font-style: normal;
  font-weight: 700;
  font-display: swap;
  src: url('../fonts/droidsans-bold.woff2') format('woff2');
}
```

`font-display: swap` sorgt dafür, dass Text sofort sichtbar ist — der
Systemstapel aus `--font-sans` trägt, bis die Datei da ist.

**Größen relativ zur Basis**, damit die Zoomeinstellung des Nutzers wirkt:

| Größe | Verwendung |
|---|---|
| `1.2em` | Schließen-Zeichen, einzelne große Glyphen |
| `1.1em` / `700` | Dialogtitel |
| `0.95em` | Statuszeile, Abschnittsüberschrift (`h3`) |
| `0.9em` | Dialogrumpf, Meldungen |
| `0.85em` | Protokolle (dann `--font-mono`, `line-height: 1.5`) |
| `0.8em` | Bildbeschriftung, Kennzahl (`700`) |
| `0.72em` | kleinste Stufe, Nebeninformation |

**Text auf Bildgrund** bekommt immer eine Kontur, sonst verschwindet er
über hellen Motiven:

```css
text-shadow: 0 1px var(--color-void);
```

---

## 6. Hintergrundtextur

Feines Rauschen, prozedural als SVG-Data-URI erzeugt — **keine Bilddatei,
kein Netzwerkaufruf**. Liegt über der Grundfarbe:

```css
background-color: var(--color-bg);
background-image: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' width='200' height='200'><filter id='n'><feTurbulence type='fractalNoise' baseFrequency='0.9' numOctaves='2' stitchTiles='stitch'/><feColorMatrix values='0 0 0 0 0  0 0 0 0 0  0 0 0 0 0  0 0 0 0.25 0'/></filter><rect width='100%' height='100%' filter='url(%23n)'/></svg>");
background-repeat: repeat;
```

Wie es funktioniert, für den Fall, dass jemand daran dreht:

- `feTurbulence type='fractalNoise'` erzeugt das Rauschen. `baseFrequency`
  steuert die Körnung — höher ist feiner; unter etwa `0.5` entstehen
  sichtbare Wolken statt Korn.
- `numOctaves='2'` legt zwei Rauschlagen übereinander. Mehr kostet
  Rechenzeit ohne sichtbaren Gewinn.
- `stitchTiles='stitch'` macht die 200×200-Kachel nahtlos. **Ohne das
  sieht man das Raster.**
- Die `feColorMatrix` nullt alle Farbkanäle und lässt nur Alpha bei `0.25`
  stehen — daher graues Korn statt bunter Sprenkel. Die vorletzte Zahl
  der letzten Zeile ist die Deckkraft; sie ist der einzige Wert, an dem
  sinnvoll zu drehen ist.
- `#` muss im Data-URI als `%23` kodiert sein (`url(%23n)`), sonst bricht
  die Referenz auf den Filter.

---

## 7. Tiefe

Das tragende Prinzip: **erhaben und eingelassen sind Spiegelbilder.**
Heller Lichtsaum oben plus dunkler Schlagschatten außen ergibt eine
herausstehende Fläche. Dasselbe Paar nach innen gekippt (`inset`) ergibt
eine Vertiefung. Wer eine neue Komponente baut, wählt eines der vier
Rezepte — und erfindet keinen fünften Schatten.

### Erhaben — alles Drückbare

```css
background-color: var(--color-action);
background-image: linear-gradient(#0000, #0003);
border: 1px solid var(--color-action-border);
box-shadow: var(--shadow-raised);
```

Der Verlauf über der Grundfarbe dunkelt nach unten ab und verstärkt die
Wölbung. Er ist Teil des Rezepts, nicht Zierde.

### Gedrückt — der Aktiv-Zustand

```css
box-shadow: var(--shadow-pressed);
```

Der Lichtsaum wandert nach außen, die Schatten nach innen: die Fläche
sinkt ein. Zusammen mit der dunkleren Grundfarbe ergibt das den
Tastendruck.

### Eingelassen — alles Anzeigende

```css
background-color: var(--color-surface-sunken);
border: var(--border-hairline);
box-shadow: var(--shadow-sunken);
```

Die drei Zeilen gehören zusammen. Eine vertiefte Fläche ohne die dunkle
Grundfarbe und die harte Kante wirkt schmutzig statt tief.

### Schwebend — alles Darüberliegende

```css
background-color: rgba(var(--color-surface-rgb), 0.75);
backdrop-filter: blur(6px);
border: var(--border-subtle);
box-shadow: var(--shadow-panel);
```

Zwei Schattenebenen: ein weiter, weicher für die Höhe, ein enger für die
Kontaktkante. Der `backdrop-filter` ist der Kern — der Untergrund scheint
durch, bleibt aber weichgezeichnet, sodass Inhalt darüber lesbar ist.

**Deckkraft nach Dringlichkeit:** 0,75 für Bedienflächen, die den
Untergrund nicht verdecken sollen · 0,9 für Meldungen, die sofort lesbar
sein müssen · opak für Dialoge mit Zahlen und Fließtext.

---

## 8. Maße

**Radien** richten sich nach der Größe des Elements, nicht nach Geschmack:

| Token | Wert | Wofür |
|---|---|---|
| `--radius-xs` | `3px` | Schaltflächen |
| `--radius-sm` | `4px` | kleine Knöpfe auf Bildgrund, Fortschrittsbalken |
| `--radius-ms` | `5px` | Aktionsknöpfe in Bildecken |
| `--radius-md` | `6px` | Bilder, Rinnen, Hinweisflächen |
| `--radius-lg` | `8px` | Medienkacheln, Meldungen |
| `--radius-xl` | `10px` | Panels, Dialoge |
| `--radius-round` | `50%` | Ringe, Punkte |

**Abstände** ausschließlich in Vielfachen von 4. Als Faustregel: `--space-2`
zwischen Geschwistern, `--space-3` zwischen Gruppen, `--space-4` zum
Rand eines Bereichs, `--space-5` als Innenrand von Dialogen.

**Ebenen** nur aus den vier Tokens. Wer eine fünfte braucht, ordnet sie
zwischen zweien ein und trägt sie hier nach — `z-index: 9999` ist
verboten.

---

## 9. Bewegung

| Token | Wert | Wofür |
|---|---|---|
| `--duration-fast` | `.15s` | Farbwechsel, Hover, Einblenden auf Zuruf |
| `--duration-base` | `.25s` | Flächen, die ganze Bereiche ein-/ausblenden |
| `--duration-slow` | `.4s` | Meldungen, die kommen und gehen |
| `--duration-spin` | `.8s` | eine Umdrehung des Ladeanzeigers |

Immer `ease`, nie `cubic-bezier` mit Überschwingen. Nichts federt, nichts
hüpft. Animiert werden **nur** `opacity`, `transform`, `background-color`,
`border-color` und `box-shadow` — alles andere erzwingt Neuberechnung des
Layouts.

Ausblenden geschieht über Deckkraft, nicht über `display`, sonst läuft der
Übergang nicht:

```css
.toast { opacity: 1; transition: opacity var(--duration-slow) var(--ease); }
.toast.is-hidden { opacity: 0; pointer-events: none; }
```

Bei Elementen, die wirklich aus dem Fluss sollen, ist `display: none` in
`.is-hidden` richtig — dann aber ohne Übergang.

---

## 10. Zustandsklassen

Ein kleiner, fester Satz. Skripte setzen und entfernen diese Klassen; sie
schreiben keine Stile direkt.

| Klasse | Bedeutung |
|---|---|
| `.is-hidden` | ausgeblendet — je nach Komponente `opacity: 0` oder `display: none` |
| `.is-active` | eingeschaltet, gedrückt gehalten |
| `.is-empty` | Behälter ohne Inhalt, zeigt Ersatzdarstellung |
| `.is-bad` | Fehlerzustand einer Zeile oder eines Eintrags |
| `.has-more` | Inhalt läuft über den sichtbaren Bereich hinaus |

Dazu zwei CSS-eigene Griffe, die Skripte überflüssig machen:

```css
.rail:empty  { display: none; }   /* leere Leisten verschwinden von selbst */
.section:first-child { border-top: none; }  /* Trennlinie ab dem zweiten */
```

---

## 11. Icons

Inline-SVG, `currentColor` als Füllung — so folgt das Icon der Textfarbe
seines Elements und braucht keine eigene Regel.

| Zusammenhang | Größe |
|---|---|
| Schaltfläche | 20×20 |
| kleiner Knopf auf Bildgrund | 14×14 |
| Knopf, der die Fläche füllt | `width: 100%; height: 100%` |

Immer `display: block` am SVG, sonst erzeugt die Zeilenhöhe einen
Spalt unter dem Icon.

---

## 12. Komponenten

### 12.1 Seitengerüst

```css
html, body { width: 100%; height: 100%; }

body {
  display: flex;
  flex-direction: column;
  margin: 0;
  background-color: var(--color-bg);
  background-image: url("data:image/svg+xml;utf8,<svg …>");  /* Abschnitt 6 */
  background-repeat: repeat;
  color: var(--color-text-body);
  font-family: var(--font-sans);
}
```

Spaltenflex auf `body` ist die Grundlage: Kopfbereiche behalten ihre Höhe,
der Hauptbereich bekommt `flex: 1 1 auto` und **zwingend** `min-height: 0`
— ohne das weigert sich ein Flex-Kind zu schrumpfen und sprengt das
Fenster.

### 12.2 Schaltfläche

```css
.btn {
  cursor: pointer;
  color: var(--color-text);
  text-shadow: 0 1px var(--color-void);
  background-color: var(--color-action);
  background-image: linear-gradient(#0000, #0003);
  border: 1px solid var(--color-action-border);
  border-radius: var(--radius-xs);
  padding: var(--space-2);            /* Textbuttons: .5em 1em */
  font-family: inherit;
  text-decoration: none;
  transition: background-color var(--duration-fast);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  box-shadow: var(--shadow-raised);
}
.btn svg { width: 20px; height: 20px; display: block; }

.btn:hover:not(:disabled)  { background-color: var(--color-action-hover); }
.btn:active:not(:disabled) {
  background-color: var(--color-action-active);
  box-shadow: var(--shadow-pressed);
}
.btn:focus-visible {
  outline: none;
  box-shadow: var(--shadow-raised), var(--focus-ring);
}
.btn:disabled  { opacity: .5; cursor: default; }
.btn.is-hidden { display: none; }

.btn-confirm { background-color: var(--color-confirm); border-color: var(--color-confirm-border); }
.btn-confirm:hover:not(:disabled)  { background-color: var(--color-confirm-hover); }
.btn-confirm:active:not(:disabled) { background-color: var(--color-confirm-active); }

.btn-cancel { background-color: var(--color-cancel); border-color: var(--color-cancel-border); }
.btn-cancel:hover:not(:disabled)  { background-color: var(--color-cancel-hover); }
.btn-cancel:active:not(:disabled) { background-color: var(--color-cancel-active); }
```

`:not(:disabled)` an allen Zustandsregeln — ein gesperrter Knopf darf
nicht auf den Mauszeiger reagieren. `display: inline-flex` zentriert
Icon wie Text ohne weitere Regeln. `padding` als ein Wert bei
Icon-Buttons, `.5em 1em` bei Beschriftung.

### 12.3 Schwebendes Panel

Eine Klasse, beliebig viele Nutzer:

```css
.panel-surface {
  background-color: rgba(var(--color-surface-rgb), 0.75);
  backdrop-filter: blur(6px);
  border: var(--border-subtle);
  border-radius: var(--radius-xl);
  padding: var(--space-3);
  box-shadow: var(--shadow-panel);
}
```

Sie trägt nur Aussehen, keine Position. Wo das Panel sitzt und wie es
innen ordnet, regelt eine zweite Klasse daneben — so lassen sich
Werkzeugleiste, Seitenleiste und Streifen aus derselben Oberfläche bauen.

### 12.4 Überlagerungsebene

Deckt einen Bereich ab und nimmt schwebende Elemente auf:

```css
.overlay-layer {
  position: absolute;
  inset: 0;
  z-index: var(--z-overlay);
  pointer-events: none;
  transition: opacity var(--duration-base) var(--ease);
}
.overlay-layer.is-hidden { opacity: 0; pointer-events: none; }
.overlay-layer > * { pointer-events: auto; }
```

Die Umkehrung von `pointer-events` ist der Kniff: Die Ebene selbst ist für
Maus und Finger durchlässig — man greift durch sie hindurch —, nur ihre
direkten Kinder fangen Eingaben. Ohne das blockiert eine unsichtbare
Fläche den ganzen Bereich darunter.

### 12.5 Werkzeugleiste

```css
.toolbar {
  position: absolute;
  left: 50%;
  bottom: var(--space-4);
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: var(--space-2);
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
}
```

Textauswahl gesperrt: schnelles, wiederholtes Klicken soll keine
Beschriftungen markieren, und auf Touch-Geräten soll kein Kontextmenü
aufspringen.

### 12.6 Vertikale Leiste

```css
.rail {
  position: absolute;
  right: var(--space-4);
  bottom: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-1);
}
.rail:empty { display: none; }
```

### 12.7 Scrollstreifen

Waagerechte Leiste mit Miniaturen, die über den sichtbaren Bereich
hinauslaufen darf:

```css
.strip {
  position: absolute;
  left: var(--space-4);
  bottom: var(--space-4);
  display: flex;
  gap: var(--space-2);
  padding: var(--space-2);
  max-width: min(420px, calc(50% - var(--space-8)));
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: thin;
  scrollbar-color: var(--scrollbar-thumb) transparent;
}
.strip:empty { display: none; }
```

Der Überlaufhinweis klebt am rechten Rand des Scrollfensters, statt mit
dem Inhalt zu wandern:

```css
.strip.has-more::after {
  content: '';
  position: sticky;
  right: 0;
  flex: 0 0 auto;
  align-self: stretch;
  width: var(--space-8);
  margin-left: calc(var(--space-8) * -1);
  border-radius: 0 var(--radius-md) var(--radius-md) 0;
  background: linear-gradient(
    to right,
    rgba(var(--color-surface-rgb), 0),
    rgba(var(--color-surface-rgb), 0.95));
  pointer-events: none;
}
```

Das negative `margin-left` hebt die eigene Breite wieder auf — der Hinweis
liegt über dem Inhalt, statt ihn zu verschieben. `position: sticky` in
einem waagerechten Scrollbehälter ist genau dafür gedacht.

### 12.8 Streifen-Element

Anklickbares Bild mit Aktionen, die erst bei Annäherung erscheinen:

```css
.strip-item {
  position: relative;
  flex: 0 0 auto;
  border-radius: var(--radius-md);
  overflow: hidden;
  cursor: zoom-in;
  line-height: 0;
  border: 1px solid var(--border-faint);
  transition: border-color var(--duration-fast) var(--ease),
              transform var(--duration-fast) var(--ease);
}
.strip-item:hover {
  border-color: var(--border-strong);
  transform: translateY(-2px);
}
.strip-item img { display: block; height: 72px; width: auto; }

.strip-item-actions {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  padding: var(--space-1);
  opacity: 0;
  pointer-events: none;
  background: linear-gradient(to top, var(--scrim-medium), rgba(0, 0, 0, 0) 60%);
  transition: opacity var(--duration-fast) var(--ease);
}
.strip-item:hover .strip-item-actions,
.strip-item:focus-within .strip-item-actions {
  opacity: 1;
  pointer-events: auto;
}

.strip-item-action {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: var(--radius-ms);
  color: var(--color-text);
  background-color: var(--scrim-soft);
  cursor: pointer;
}
.strip-item-action:hover { background-color: var(--scrim-hover); }
.strip-item-action:focus-visible { outline: none; box-shadow: var(--focus-ring); }
.strip-item-action svg { width: 14px; height: 14px; }
```

`line-height: 0` am Behälter entfernt den Spalt unter dem Bild, sonst
sitzt der Rahmen nicht bündig. `:focus-within` neben `:hover` bringt die
Aktionen auch bei Tastaturbedienung zum Vorschein — ohne das sind sie mit
der Tastatur unerreichbar.

### 12.9 Medienkachel

Eingelassene Fläche für Bild oder Video mit Beschriftung und Eckknopf:

```css
.media-tile {
  position: relative;
  background-color: var(--color-surface-sunken);
  border: var(--border-hairline);
  border-radius: var(--radius-lg);
  overflow: hidden;
  box-shadow: var(--shadow-sunken);
}
.media-tile video,
.media-tile img {
  display: block;
  width: 100%;
  aspect-ratio: 16 / 9;
  background-color: var(--color-void);
  object-fit: contain;
}
.media-tile-label {
  position: absolute;
  bottom: 0;
  left: 0;
  right: 0;
  padding: var(--space-1) 10px;
  background: linear-gradient(0deg, #000000b3, transparent);
  color: var(--color-text);
  font-size: .8em;
  text-shadow: 0 1px var(--color-void);
}
.media-tile-action {
  position: absolute;
  top: var(--space-1);
  right: var(--space-1);
  width: 22px;
  height: 22px;
  padding: 3px;
  background: var(--scrim-soft);
  border: 1px solid var(--border-medium);
  border-radius: var(--radius-sm);
  color: var(--color-text);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
}
.media-tile-action svg { width: 100%; height: 100%; display: block; }
```

`object-fit: contain` statt `cover`: Inhalt, dessen Seitenverhältnis
unbekannt ist, darf nicht beschnitten werden. Die Beschriftung liegt in
einem Verlauf statt auf einer Fläche — so bleibt sie über hellen wie
dunklen Motiven lesbar, ohne einen Balken über das Bild zu legen.

### 12.10 Vollflächiger Medienbereich

```css
.stage {
  position: relative;
  flex: 1 1 auto;
  min-height: 0;
  background-color: var(--color-void);
  overflow: hidden;
}
.stage.is-empty {
  background-color: var(--color-bg);
  background-image: url("data:image/svg+xml;utf8,<svg …>");
  background-repeat: repeat;
}
.stage-media {
  width: 100%;
  height: 100%;
  object-fit: contain;
  background-color: var(--color-void);
  display: block;
}
.stage-media.is-zoomed { object-fit: cover; }
.stage-empty {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-3);
}
```

Zoomen ist nichts weiter als der Wechsel von `contain` zu `cover` — kein
`transform`, keine Berechnung. Der leere Zustand fällt auf den
Seitengrund samt Rauschtextur zurück, statt schwarz zu bleiben.

### 12.11 Dialog

```css
.modal-backdrop {
  position: fixed;
  inset: 0;
  background-color: var(--scrim-backdrop);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: var(--z-modal);
}
.modal-backdrop.is-hidden { display: none; }

.modal {
  background-color: var(--color-surface);
  border: var(--border-subtle);
  border-radius: var(--radius-xl);
  padding: var(--space-5);
  max-width: 480px;
  width: calc(100% - var(--space-8));
  max-height: calc(100vh - var(--space-8) * 2);
  overflow-y: auto;
  box-shadow: var(--shadow-panel);
  color: var(--color-text);
}

.modal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  margin-bottom: var(--space-3);
}
.modal-header-actions { display: flex; align-items: center; gap: var(--space-2); }
.modal-title { font-size: 1.1em; font-weight: 700; margin: 0; }
.modal-close { padding: 2px 10px; font-size: 1.2em; line-height: 1; }
.modal-body  { font-size: .9em; }
```

Der Dialog ist die einzige **opake** schwebende Fläche: Wo Zahlen und
Fließtext stehen, stört ein durchscheinender Untergrund. Die `calc()`-Maße
halten auf schmalen Fenstern ringsum Rand frei, statt bündig abzuschneiden.

### 12.12 Abschnitte und Wertezeilen

Gliederung innerhalb eines Dialogs, ohne dass ein Skript wissen muss,
welcher Abschnitt oben steht:

```css
.detail-section {
  border-top: var(--border-subtle);
  padding-top: 10px;
  margin-top: 10px;
}
.detail-section:first-child {
  border-top: none;
  padding-top: 0;
  margin-top: 0;
}
.detail-section h3 { font-size: .95em; margin: 0 0 6px; }

.detail-row {
  display: flex;
  justify-content: space-between;
  gap: var(--space-3);
  padding: 2px 0;
}
.detail-row-label { color: var(--color-text-muted); }
```

Beschriftung links, Wert rechts, dazwischen `space-between` — die Spalte
richtet sich ohne Tabelle und ohne feste Breiten aus.

### 12.13 Protokoll

```css
.log-list {
  max-height: 180px;
  overflow-y: auto;
  font-family: var(--font-mono);
  font-size: .85em;
  line-height: 1.5;
}
.log-entry { display: flex; gap: var(--space-2); }
.log-entry-time { color: var(--color-text-dim); flex-shrink: 0; }
.log-entry.is-bad { color: var(--color-text-danger); }
```

`flex-shrink: 0` am Zeitstempel: Er behält seine Breite, der Text daneben
bricht um. Monospace, damit die Zeitspalte flimmerfrei untereinander steht.

### 12.14 Meldung

```css
.toast {
  position: absolute;
  top: var(--space-4);
  left: 50%;
  transform: translateX(-50%);
  background-color: rgba(var(--color-surface-rgb), 0.9);
  border: var(--border-subtle);
  border-radius: var(--radius-lg);
  padding: var(--space-2) var(--space-4);
  color: var(--color-text);
  font-size: .9em;
  box-shadow: var(--shadow-panel);
  z-index: var(--z-toast);
  opacity: 1;
  transition: opacity var(--duration-slow) var(--ease);
}
.toast.is-hidden { opacity: 0; pointer-events: none; }
```

Deckkraft 0,9 statt 0,75 — eine Meldung muss auch über unruhigem
Untergrund sofort lesbar sein.

### 12.15 Vollbild-Betrachter

```css
.lightbox {
  position: absolute;
  inset: 0;
  z-index: var(--z-lightbox);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-8);
  background-color: var(--scrim-strong);
  cursor: zoom-out;
}
.lightbox.is-hidden { display: none; }
.lightbox-image {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-lifted);
}
```

`cursor: zoom-out` auf der ganzen Fläche sagt, dass ein Klick irgendwo
schließt — das Gegenstück zum `zoom-in` der Miniatur.

### 12.16 Ladeanzeiger

```css
@keyframes spin { to { transform: rotate(1turn); } }

.spinner {
  border: 3px solid #ffffff26;
  border-top-color: #fff9;
  border-radius: var(--radius-round);
  width: 32px;
  height: 32px;
  animation: spin var(--duration-spin) linear infinite;
}
.spinner-sm { width: 16px; height: 16px; border-width: 2px; }
```

Ein Ring aus vier Rahmenkanten, von denen eine heller ist. Kein SVG, keine
Abhängigkeit, vier Zeilen.

### 12.17 Statuszeile

```css
.status-text {
  color: var(--color-text-secondary);
  font-size: .95em;
  margin: 0;
  text-align: center;
}
```

### 12.18 Kennzahl mit Verlauf

Kompaktes Widget für einen Wert samt Trend, gedacht für die
Werkzeugleiste:

```css
.stat-widget {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  width: 76px;
  padding: var(--space-1) var(--space-2);
  color: var(--color-text);
}
.stat-widget-value {
  font-weight: 700;
  font-size: .8em;
  line-height: 1.2;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}
.stat-widget-meta {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 16px;
  font-size: .72em;
  color: var(--color-text-muted);
  white-space: nowrap;
}
.stat-widget-meta .sparkline {
  width: 60px;
  height: 16px;
  color: var(--color-accent-positive);
}
```

**Feste Breite und feste Zeilenhöhe sind der Zweck**, nicht Willkür: Ohne
sie springt die Leiste bei jeder Wertänderung. Die Sparkline ist ein
Inline-SVG mit `currentColor`.

### 12.19 Fortschritt

Eingelassene Rinne, gefüllt mit Verlauf und laufender Schraffur:

```css
.progress-track {
  background-color: var(--color-surface-sunken);
  border: var(--border-hairline);
  border-radius: var(--radius-md);
  width: 100%;
  padding: 2px;
  position: relative;
  overflow: hidden;
  box-shadow: var(--shadow-sunken);
}
.progress-bar {
  background-color: var(--color-confirm);
  background-image:
    repeating-linear-gradient(-45deg, #0000, #0000 5px, #ffffff4d 5px 10px),
    linear-gradient(90deg,
      var(--color-accent-warm),
      var(--color-accent-positive),
      var(--color-confirm));
  background-size: 100%;
  border-radius: var(--radius-sm);
  height: 100%;
  transition: width var(--duration-fast);
  overflow: hidden;
  box-shadow:
    inset 1px 1px #ffffff26,
    inset 0 0 5px #ffffff0d,
    0 0 5px #00000080,
    3px 3px 3px #00000080;
}
```

Zwei übereinanderliegende Verläufe: die diagonale Schraffur oben, der
Farbverlauf darunter. Weil `background-size: 100%` am Balken hängt und
nicht an der Rinne, wandert die Farbe mit der Breite — **je voller, desto
grüner**. Die Höhe gibt der Behälter vor.

### 12.20 Eingabefelder

Zwei Sorten, nach Zweck unterschieden. Ein Feld zum **Lesen und Kopieren**
ist tief eingelassen wie eine Anzeige:

```css
.field-readonly {
  text-align: left;
  color: var(--color-text);
  cursor: text;
  background-color: var(--color-surface-sunken);
  border: var(--border-hairline);
  border-radius: 12px;
  width: 100%;
  height: 24px;
  padding: 3px 10px;
  transition-property: background-color, color, box-shadow;
  transition-duration: var(--duration-base);
  box-shadow: var(--shadow-sunken);
}
.field-readonly:focus {
  background-color: #0e1018;
  outline: none;
  box-shadow:
    1px 1px 1px #ffffff1a,
    0 0 5px #ffffff1a,
    inset 0 0 5px #00000080,
    inset 5px 5px 10px #0000004d,
    var(--focus-ring);
}
```

Ein Feld zum **Schreiben** ist flacher und heller — es lädt ein:

```css
.field {
  color: var(--color-text);
  cursor: text;
  background-color: var(--color-surface-field);
  border: 1px solid #08090c;
  border-radius: var(--radius-sm);
  width: 100%;
  padding: 6px 10px;
  font-family: inherit;
  transition-property: background-color, color, box-shadow;
  transition-duration: var(--duration-base);
  box-shadow:
    1px 1px 1px #ffffff1a,
    0 0 5px #ffffff0d,
    inset 0 0 5px #0000004d,
    inset 5px 5px 10px #0000001a;
}
.field::placeholder { color: var(--color-placeholder); }
.field:focus {
  background-color: #1d1f2c;
  outline: none;
  box-shadow:
    1px 1px 1px #ffffff1a,
    0 0 5px #ffffff1a,
    inset 0 0 5px #00000080,
    inset 5px 5px 10px #0000004d,
    var(--focus-ring);
}
```

Beide dunkeln beim Fokus **ab** statt auf und bekommen den Halo. Das
`outline: none` ist nur zulässig, weil der Halo es ersetzt.

### 12.21 Hinweisfläche

```css
.notice-warn {
  background-color: var(--color-warn-bg);
  border: 1px solid var(--color-warn-border);
  border-radius: var(--radius-md);
  padding: var(--space-4);
  color: var(--color-warn-text);
  text-align: left;
}
```

Die einzige warme Fläche im System.

### 12.22 Freihand-Overlay

Durchsichtige Zeichenebene über einer Medienfläche. Canvas, kein DOM:

```css
.paint-overlay {
  position: absolute;
  inset: 0;
  pointer-events: none;
}
.stage-media.is-painting { cursor: crosshair; }
```

Zeichenwerte, damit Striche über beliebigem Bildinhalt bestehen:

| Größe | Wert |
|---|---|
| Strichbreite | `3` × Skalierungsfaktor |
| Linienenden und -ecken | `round` |
| Punkt bei Klick ohne Zug | Kreis, Radius `Strichbreite / 2` |
| Zeigerpunkt | Radius `6` × Skalierungsfaktor |
| Haltezeit | 5000 ms volle Deckkraft |
| Ausblenden | 1000 ms lineare Rampe auf 0 |

```js
const FADE_START_MS = 5000;
const FADE_DURATION_MS = 1000;

function strokeAlpha(ageMs) {
  if (ageMs <= FADE_START_MS) return 1;
  return Math.max(0, 1 - (ageMs - FADE_START_MS) / FADE_DURATION_MS);
}
```

**Ein Timer für die gesamte Zeichnung**, nicht einer je Strich: Jede neue
Aktion setzt die Frist für alles zurück. Sonst zerfällt eine
zusammenhängende Skizze beim Verblassen in Einzelteile. Die Zeigerpunkte
verblassen nie — sie verschwinden nur, wenn der Zeiger die Fläche verlässt.

Der Zeichenschleife (`requestAnimationFrame`) läuft nur, solange etwas
sichtbar ist, und hält danach an.

---

## 13. Neue Komponenten bauen

Der Reihe nach:

1. **Welche Materialebene?** Drückbar → erhaben. Anzeigend → eingelassen.
   Darüberliegend → schwebend. Das Rezept aus Abschnitt 7 vollständig
   übernehmen, alle Zeilen.
2. **Radius nach Größe** aus Abschnitt 8, nicht nach Gefühl.
3. **Abstände** aus den `--space-*`-Tokens.
4. **Farben** aus Abschnitt 3. Reicht keine, siehe unten.
5. **Zustände**: `:hover`, `:active`, `:disabled`, `:focus-visible` — alle
   vier, jedes Mal. `:hover` und `:active` immer mit `:not(:disabled)`.
6. **Übergang** nur auf `opacity`, `transform`, `background-color`,
   `border-color`, `box-shadow`; Dauer aus den `--duration-*`-Tokens.

**Wenn eine Farbe fehlt:** Zuerst prüfen, ob eine vorhandene die Rolle
trägt — meistens ja. Wenn wirklich nicht, den neuen Wert aus der
benachbarten Familie ableiten (Hover heller, Aktiv dunkler, Rahmen
deutlich dunkler als die Fläche), als Token in Abschnitt 4 eintragen und
in Abschnitt 3 mit seiner Rolle beschreiben. Niemals einen rohen Wert in
einer Komponentenregel stehen lassen.

**Wenn eine Ebene fehlt:** zwischen zwei bestehende `--z-*`-Werte
einordnen und nachtragen. Die Lücken (10 → 20 → 100 → 110) sind dafür da.

---

## 14. Pflichten

Nichts gilt als fertig, bevor das hier steht.

**Tastaturbedienung.** Jedes bedienbare Element hat einen
`:focus-visible`-Zustand mit `--focus-ring`. `outline: none` ist nur
zulässig, wenn der Halo an seine Stelle tritt. Was bei `:hover`
erscheint, muss auch bei `:focus-within` erscheinen — sonst ist es mit
der Tastatur unerreichbar.

**Bewegungsempfindlichkeit.** Einmal global, für alles:

```css
@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    animation-duration: .01ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: .01ms !important;
    scroll-behavior: auto !important;
  }
}
```

**Kontrast.** `--color-text-dim` (Weiß bei 0,5) erreicht auf
`--color-surface` etwa 4,2:1 und liegt damit **unter** den 4,5:1, die für
Fließtext gefordert sind. Zulässig ist es nur für Beiwerk in normaler
Größe — Zeitstempel, Zähler. Für alles, was gelesen werden muss, mindestens
`--color-text-muted` nehmen, besser `--color-text`.

**Berührungsflächen.** Die 22×22-Knöpfe dieses Systems sind für Zeigegeräte
gedacht. Auf Touch-Oberflächen gehört eine Fläche von mindestens 44×44
darunter — über Innenabstand oder ein `::after` mit negativen Rändern,
nicht durch Vergrößern des sichtbaren Knopfes.

**Kein fremder Server.** Schriften werden mitgeliefert, Icons sind inline,
Texturen sind Data-URIs. Eine Oberfläche aus diesem System muss ohne
Netzzugang außerhalb der eigenen Herkunft vollständig funktionieren.
