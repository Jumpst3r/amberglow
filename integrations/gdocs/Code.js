/**
 * Amberglow citations for Google Docs.
 *
 * The sidebar frames the citation pane served by your Amberglow instance
 * (/addins/gdocs/), which searches the library and renders citations with
 * the same engine as the web app. The pane cannot touch the document itself,
 * so it sends each edit here as a message; Sidebar.html relays it to the
 * function of the same name below. Only the functions in RELAYED can be
 * reached that way.
 *
 * Citations are named ranges called "technorag:cite:<cluster id>" and the
 * bibliography is the named range "technorag:bib". Which papers each citation
 * cites, their CSL-JSON and the chosen style are stored in the document's
 * properties, so they travel with the document (and with File → Make a copy).
 *
 * This file is plain Apps Script (V8). Nothing here calls the network.
 */

var CITE_PREFIX = 'technorag:cite:';
var BIB_NAME = 'technorag:bib';
var DATA_KEY = 'technorag.data';
// Properties hold at most 9 KB per value; 2000 characters stays under that
// even when every character needs four bytes of UTF-8.
var CHUNK = 2000;

function onInstall(e) {
  onOpen(e);
}

function onOpen() {
  DocumentApp.getUi()
    .createAddonMenu()
    .addItem('Open citations', 'showSidebar')
    .addToUi();
}

function instanceUrl_() {
  var url =
    PropertiesService.getScriptProperties().getProperty('INSTANCE_URL') ||
    PropertiesService.getUserProperties().getProperty('instanceUrl') ||
    '';
  return url.replace(/\/+$/, '');
}

function showSidebar() {
  var url = instanceUrl_();
  var template = HtmlService.createTemplateFromFile(url ? 'Sidebar' : 'Setup');
  template.instanceUrl = url;
  DocumentApp.getUi().showSidebar(template.evaluate().setTitle('Amberglow citations'));
}

/** Saves the instance address from the setup form and opens the pane. */
function setInstanceUrl(url) {
  url = String(url || '').trim().replace(/\/+$/, '');
  if (!/^https:\/\/[^\s\/?#]+$/.test(url)) {
    throw new Error('Enter the https:// address of your Amberglow instance, with no path.');
  }
  PropertiesService.getUserProperties().setProperty('instanceUrl', url);
  showSidebar();
}

// ── Key (per person, never stored in the document) ─────────────────────────

function getToken() {
  return PropertiesService.getUserProperties().getProperty('token');
}

function setToken(token) {
  var props = PropertiesService.getUserProperties();
  if (token) props.setProperty('token', String(token));
  else props.deleteProperty('token');
}

// ── Stored citation data (per document) ────────────────────────────────────

function loadData() {
  var props = PropertiesService.getDocumentProperties();
  var n = Number(props.getProperty(DATA_KEY + '.n') || 0);
  if (!n) return null;
  var json = '';
  for (var i = 0; i < n; i++) json += props.getProperty(DATA_KEY + '.' + i) || '';
  try {
    return JSON.parse(json);
  } catch (e) {
    return null;
  }
}

function saveData(data) {
  var json = JSON.stringify(data);
  var props = PropertiesService.getDocumentProperties();
  var old = Number(props.getProperty(DATA_KEY + '.n') || 0);
  var batch = {};
  var n = 0;
  for (var i = 0; i < json.length; i += CHUNK) batch[DATA_KEY + '.' + n++] = json.slice(i, i + CHUNK);
  batch[DATA_KEY + '.n'] = String(n);
  props.setProperties(batch);
  for (var j = n; j < old; j++) props.deleteProperty(DATA_KEY + '.' + j);
}

// ── Citations ──────────────────────────────────────────────────────────────

/** Where an element sits: its child index at every level, then the offset. */
function position_(element, offset) {
  var path = [offset];
  var current = element;
  var parent = current.getParent();
  while (parent) {
    path.unshift(parent.getChildIndex(current));
    current = parent;
    parent = current.getParent();
  }
  return path;
}

function comparePositions_(a, b) {
  for (var i = 0; i < Math.min(a.length, b.length); i++) {
    if (a[i] !== b[i]) return a[i] - b[i];
  }
  return a.length - b.length;
}

/** The document's citations in reading order, one per cluster id. */
function citationRanges_() {
  var seen = {};
  return DocumentApp.getActiveDocument()
    .getNamedRanges()
    .filter(function (nr) {
      return nr.getName().indexOf(CITE_PREFIX) === 0;
    })
    .map(function (nr) {
      var elements = nr.getRange().getRangeElements();
      if (!elements.length) return null;
      var first = elements[0];
      return {
        namedRange: nr,
        id: nr.getName().slice(CITE_PREFIX.length),
        position: position_(first.getElement(), first.isPartial() ? first.getStartOffset() : 0),
      };
    })
    .filter(function (c) {
      if (!c || seen[c.id]) return false;
      seen[c.id] = true;
      return true;
    })
    .sort(function (a, b) {
      return comparePositions_(a.position, b.position);
    });
}

function listCitations() {
  return citationRanges_().map(function (c) {
    return c.id;
  });
}

/** Where to type: the cursor, or the end of the selection. */
function insertionPoint_(doc) {
  var cursor = doc.getCursor();
  if (cursor) {
    var element = cursor.getElement();
    var offset = cursor.getOffset();
    if (element.getType() === DocumentApp.ElementType.TEXT) return { text: element.asText(), offset: offset };
    // On a paragraph the offset is a child index, not a character.
    if (element.insertText) return { container: element, childIndex: offset };
  }
  var selection = doc.getSelection();
  if (selection) {
    var elements = selection.getRangeElements();
    var last = elements[elements.length - 1];
    var el = last.getElement();
    if (el.editAsText) {
      var text = el.editAsText();
      var end = last.isPartial() ? last.getEndOffsetInclusive() + 1 : text.getText().length;
      return { text: text, offset: end };
    }
  }
  throw new Error('Click in the document where the citation should go, then try again.');
}

function insertCitation(clusterId, citation) {
  var doc = DocumentApp.getActiveDocument();
  var point = insertionPoint_(doc);
  var text;
  var start;
  if (point.text) {
    text = point.text;
    start = point.offset;
    text.insertText(start, citation);
  } else {
    text = point.container.insertText(point.childIndex, citation);
    start = 0;
  }
  doc.addNamedRange(CITE_PREFIX + clusterId, doc.newRange().addElement(text, start, start + citation.length - 1).build());
  doc.setCursor(doc.newPosition(text, start + citation.length));
}

function setCitationTexts(texts) {
  var doc = DocumentApp.getActiveDocument();
  citationRanges_().forEach(function (c) {
    var replacement = texts[c.id];
    if (!replacement) return;
    var element = c.namedRange.getRange().getRangeElements()[0];
    var text = element.getElement().editAsText();
    var start = element.isPartial() ? element.getStartOffset() : 0;
    var end = element.isPartial() ? element.getEndOffsetInclusive() : text.getText().length - 1;
    if (text.getText().slice(start, end + 1) === replacement) return;
    c.namedRange.remove();
    // Insert before deleting, so the new text takes the old text's formatting
    // and an element that held only the citation is never left empty.
    text.insertText(end + 1, replacement);
    text.deleteText(start, end);
    doc.addNamedRange(CITE_PREFIX + c.id, doc.newRange().addElement(text, start, start + replacement.length - 1).build());
  });
}

// ── Bibliography ───────────────────────────────────────────────────────────

function bibliographyRange_() {
  var found = DocumentApp.getActiveDocument().getNamedRanges(BIB_NAME);
  return found.length ? found[0] : null;
}

function hasBibliography() {
  return !!bibliographyRange_();
}

/** The body-level paragraph holding an element. */
function topLevel_(element) {
  var current = element;
  while (current.getParent() && current.getParent().getType() !== DocumentApp.ElementType.BODY_SECTION) {
    current = current.getParent();
  }
  return current;
}

function decodeEntities_(s) {
  return s
    .replace(/&#(\d+);/g, function (_, n) {
      return String.fromCharCode(Number(n));
    })
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&');
}

/** The italic runs of a citeproc HTML entry, as plain strings. */
function italicRuns_(html) {
  var runs = [];
  var re = /<(i|em)\b[^>]*>([\s\S]*?)<\/\1>/g;
  var m;
  while ((m = re.exec(html))) {
    var run = decodeEntities_(m[2].replace(/<[^>]+>/g, ''));
    if (run) runs.push(run);
  }
  return runs;
}

function insertEntries_(body, index, bibliography, heading) {
  var entries = bibliography.text.length ? bibliography.text : ['(No citations yet.)'];
  var out = [];
  if (heading) {
    var title = body.insertParagraph(index, heading);
    title.setHeading(DocumentApp.ParagraphHeading.HEADING1);
    out.push(title);
    index += 1;
  }
  return out.concat(entries.map(function (entry, i) {
    var paragraph = body.insertParagraph(index + i, entry);
    paragraph.setHeading(DocumentApp.ParagraphHeading.NORMAL);
    paragraph.setIndentStart(bibliography.hangingIndent ? 36 : 0);
    paragraph.setIndentFirstLine(0);
    // Titles and venues are italic in most styles; find each italic run of
    // the HTML entry in the text entry and italicise it there.
    var text = paragraph.editAsText();
    var from = 0;
    italicRuns_(bibliography.html[i] || '').forEach(function (run) {
      var at = entry.indexOf(run, from);
      if (at < 0) return;
      text.setItalic(at, at + run.length - 1, true);
      from = at + run.length;
    });
    return paragraph;
  }));
}

function writeBibliography(bibliography, create, opts) {
  var heading = opts && opts.heading ? String(opts.heading) : '';
  var doc = DocumentApp.getActiveDocument();
  var body = doc.getBody();
  var existing = bibliographyRange_();
  var inserted;

  if (existing) {
    var old = [];
    existing.getRange().getRangeElements().forEach(function (re) {
      var p = topLevel_(re.getElement());
      if (old.indexOf(p) < 0) old.push(p);
    });
    existing.remove();
    inserted = insertEntries_(body, body.getChildIndex(old[0]), bibliography, heading);
    old.forEach(function (p) {
      try {
        p.removeFromParent();
      } catch (e) {
        // The last paragraph of a document cannot be removed; empty it.
        p.editAsText().setText('');
      }
    });
  } else {
    if (!create) return;
    var cursor = doc.getCursor();
    var index = cursor ? body.getChildIndex(topLevel_(cursor.getElement())) + 1 : body.getNumChildren();
    inserted = insertEntries_(body, index, bibliography, heading);
  }

  var range = doc.newRange();
  inserted.forEach(function (p) {
    range.addElement(p);
  });
  doc.addNamedRange(BIB_NAME, range.build());
}

// ── Navigation and unlinking ───────────────────────────────────────────────

/** Selects the citation with this cluster id. */
function selectCitation(clusterId) {
  var doc = DocumentApp.getActiveDocument();
  var found = doc.getNamedRanges(CITE_PREFIX + clusterId);
  if (!found.length) throw new Error('That citation is no longer in the document.');
  doc.setSelection(found[0].getRange());
}

/** Turns every citation and the bibliography into plain text. */
function unlinkCitations() {
  DocumentApp.getActiveDocument()
    .getNamedRanges()
    .forEach(function (nr) {
      var name = nr.getName();
      if (name.indexOf(CITE_PREFIX) === 0 || name === BIB_NAME) nr.remove();
    });
}
