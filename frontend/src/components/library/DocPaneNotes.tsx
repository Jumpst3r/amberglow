import { useCallback, useEffect, useRef, useState } from "react";
import { useEditor, EditorContent } from "@tiptap/react";
import { Extension } from "@tiptap/core";
import StarterKit from "@tiptap/starter-kit";
import Collaboration from "@tiptap/extension-collaboration";
import { yCursorPlugin, defaultSelectionBuilder } from "@tiptap/y-tiptap";
import Placeholder from "@tiptap/extension-placeholder";
import TaskList from "@tiptap/extension-task-list";
import TaskItem from "@tiptap/extension-task-item";
import * as Y from "yjs";
import { authFetch } from "../../lib/authFetch";
import { CollabProvider } from "../../lib/CollabProvider";
import { NotesSkeleton } from "./Skeletons";

const CURSOR_COLORS = [
  "#e06c75", "#61afef", "#98c379", "#d19a66", "#c678dd",
  "#56b6c2", "#e5c07b", "#be5046",
];

function hashColor(name: string): string {
  let h = 0;
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) | 0;
  return CURSOR_COLORS[Math.abs(h) % CURSOR_COLORS.length];
}

interface DocPaneNotesProps {
  docId: string;
  canWrite: boolean;
}

export default function DocPaneNotes({ docId, canWrite }: DocPaneNotesProps) {
  const [ydoc, setYdoc] = useState<Y.Doc | null>(null);
  const [loading, setLoading] = useState(true);
  // Notes that arrived with an import (a Zotero note) are stored as HTML with
  // no editor state yet; the editor is built from them on first open.
  const [seedHtml, setSeedHtml] = useState("");
  const [userName, setUserName] = useState("");

  useEffect(() => {
    authFetch("/api/auth/me", { credentials: "include" })
      .then((r) => r.ok ? r.json() : null)
      .then((data) => { if (data?.name) setUserName(data.name); })
      .catch(() => {});
  }, []);

  useEffect(() => {
    const doc = new Y.Doc();
    let cancelled = false;

    authFetch(`/api/user/documents/${docId}/notes`, { credentials: "include" })
      .then((r) => r.ok ? r.json() : { yjs_state: "", markdown: "" })
      .then((data) => {
        if (cancelled) return;
        if (data.yjs_state) {
          const binary = Uint8Array.from(atob(data.yjs_state), (c) => c.charCodeAt(0));
          Y.applyUpdate(doc, binary);
          setSeedHtml("");
        } else {
          setSeedHtml(typeof data.markdown === "string" && data.markdown.trim().startsWith("<") ? data.markdown : "");
        }
        setYdoc(doc);
        setLoading(false);
      })
      .catch(() => {
        if (!cancelled) { setYdoc(doc); setLoading(false); }
      });

    return () => {
      cancelled = true;
      doc.destroy();
      setYdoc(null);
      setLoading(true);
    };
  }, [docId]);

  if (loading || !ydoc) return <NotesSkeleton toolbar={canWrite} />;

  return <NotesEditor key={docId} docId={docId} ydoc={ydoc} canWrite={canWrite} userName={userName} seedHtml={seedHtml} />;
}

// ── Editor (only mounts once Y.Doc is ready) ───────────────────

function NotesEditor({ docId, ydoc, canWrite, userName, seedHtml }: { docId: string; ydoc: Y.Doc; canWrite: boolean; userName: string; seedHtml: string }) {
  const providerRef = useRef<CollabProvider | null>(null);
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Create provider synchronously so awareness is available for the editor.
  if (canWrite && !providerRef.current) {
    providerRef.current = new CollabProvider(docId, ydoc);
  }

  // Set awareness user info when userName loads.
  useEffect(() => {
    if (!providerRef.current || !userName) return;
    providerRef.current.awareness.setLocalStateField("user", {
      name: userName,
      color: hashColor(userName),
    });
  }, [userName]);

  // Cleanup provider on unmount or when canWrite/docId changes.
  useEffect(() => {
    if (!canWrite) {
      providerRef.current?.destroy();
      providerRef.current = null;
      return;
    }
    return () => {
      providerRef.current?.destroy();
      providerRef.current = null;
    };
  }, [docId, ydoc, canWrite]);

  // A save the server refuses (the note is over its size cap, or the account
  // is out of storage) is said in the pane: the text stays in the editor, but
  // it is not stored until the reader makes room.
  const [saveError, setSaveError] = useState<string | null>(null);
  // A quiet word beside the toolbar: "Saving…" while an edit waits for the
  // debounced save or is on its way, "Saved" once the server has it.
  const [saveState, setSaveState] = useState<"idle" | "saving" | "saved">("idle");
  const savingRef = useRef(0);

  const save = useCallback(() => {
    const seq = ++savingRef.current;
    const state = Y.encodeStateAsUpdate(ydoc);
    const b64 = btoa(String.fromCharCode(...state));
    const text = ydoc.getXmlFragment("default").toJSON() || "";
    authFetch(`/api/user/documents/${docId}/notes`, {
      method: "PUT",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ yjs_state: b64, markdown: typeof text === "string" ? text : "" }),
    })
      .then(async (res) => {
        // Only the latest save may report: an older one finishing late must
        // not say "Saved" over edits still waiting.
        const latest = seq === savingRef.current && !saveTimerRef.current;
        if (res.ok) {
          setSaveError(null);
          if (latest) setSaveState("saved");
          return;
        }
        if (latest) setSaveState("idle");
        if (res.status === 413) {
          const body = await res.json().catch(() => null);
          const message = typeof body?.message === "string" ? body.message : typeof body?.error === "string" ? body.error : "";
          setSaveError(`Not saved. ${message || "These notes are too large to store."}`);
        }
      })
      .catch(() => { if (seq === savingRef.current && !saveTimerRef.current) setSaveState("idle"); });
  }, [docId, ydoc]);

  // Save on local doc changes (debounced 3s).
  useEffect(() => {
    if (!canWrite) return;
    const handler = (_update: Uint8Array, origin: unknown) => {
      if (origin instanceof CollabProvider) return;
      if (saveTimerRef.current) clearTimeout(saveTimerRef.current);
      setSaveState("saving");
      saveTimerRef.current = setTimeout(() => { saveTimerRef.current = null; save(); }, 3000);
    };
    ydoc.on("update", handler);
    return () => {
      ydoc.off("update", handler);
      if (saveTimerRef.current) {
        clearTimeout(saveTimerRef.current);
        save();
      }
    };
  }, [ydoc, canWrite, save]);

  const editor = useEditor(
    {
      editable: canWrite,
      extensions: [
        StarterKit.configure({
          undoRedo: false,
        }),
        Collaboration.configure({
          document: ydoc,
        }),
        ...(providerRef.current
          ? [
              Extension.create({
                name: "collaborationCursor",
                addProseMirrorPlugins() {
                  const awareness = providerRef.current!.awareness;
                  awareness.setLocalStateField("user", {
                    name: userName || `User ${awareness.doc.clientID}`,
                    color: hashColor(userName || String(awareness.doc.clientID)),
                  });
                  return [
                    yCursorPlugin(awareness, {
                      cursorBuilder: (user: { name?: string; color?: string }) => {
                        const cursor = document.createElement("span");
                        cursor.classList.add("collaboration-cursor__caret");
                        cursor.style.borderColor = user.color || "#ffa500";
                        const label = document.createElement("div");
                        label.classList.add("collaboration-cursor__label");
                        label.style.backgroundColor = user.color || "#ffa500";
                        label.textContent = user.name || "Anonymous";
                        cursor.appendChild(label);
                        return cursor;
                      },
                      selectionBuilder: defaultSelectionBuilder,
                    }),
                  ];
                },
              }),
            ]
          : []),
        Placeholder.configure({
          placeholder: "Start writing notes…",
        }),
        TaskList,
        TaskItem.configure({ nested: true }),
      ],
    },
    [ydoc]
  );

  // Build the editor state from imported HTML once, when there is none yet.
  // Writing it goes through the usual save, so the next open loads the state.
  const seededRef = useRef(false);
  useEffect(() => {
    if (!editor || !seedHtml || seededRef.current || !editor.isEmpty) return;
    seededRef.current = true;
    editor.commands.setContent(seedHtml);
  }, [editor, seedHtml]);

  return (
    <div className="notes-editor-container">
      {canWrite && editor && <NotesToolbar editor={editor} />}
      {saveError && <div className="notes-save-error" role="alert">{saveError}</div>}
      <div className="notes-editor-content">
        <EditorContent editor={editor} />
      </div>
      {!canWrite && (
        <div className="notes-readonly-badge">Read-only</div>
      )}
      {canWrite && (
        <span className="notes-save-state" role="status" aria-live="polite">
          {saveError ? "" : saveState === "saving" ? "Saving…" : saveState === "saved" ? "Saved" : ""}
        </span>
      )}
    </div>
  );
}

// ── Toolbar ─────────────────────────────────────────────────────

function NotesToolbar({ editor }: { editor: ReturnType<typeof useEditor> }) {
  if (!editor) return null;

  const btn = (
    label: string,
    action: () => void,
    active: boolean,
    title: string
  ) => (
    <button
      key={label}
      className={`notes-toolbar-btn${active ? " notes-toolbar-btn--active" : ""}`}
      onClick={(e) => { e.preventDefault(); action(); }}
      title={title}
      type="button"
    >
      {label}
    </button>
  );

  return (
    <div className="notes-toolbar" role="toolbar" aria-label="Text formatting">
      <div className="notes-toolbar-group">
        {btn("B", () => editor.chain().focus().toggleBold().run(), editor.isActive("bold"), "Bold")}
        {btn("I", () => editor.chain().focus().toggleItalic().run(), editor.isActive("italic"), "Italic")}
        {btn("U", () => editor.chain().focus().toggleUnderline().run(), editor.isActive("underline"), "Underline")}
        {btn("S", () => editor.chain().focus().toggleStrike().run(), editor.isActive("strike"), "Strikethrough")}
        {btn("<>", () => editor.chain().focus().toggleCode().run(), editor.isActive("code"), "Inline code")}
      </div>
      <div className="notes-toolbar-sep" />
      <div className="notes-toolbar-group">
        {btn("H1", () => editor.chain().focus().toggleHeading({ level: 1 }).run(), editor.isActive("heading", { level: 1 }), "Heading 1")}
        {btn("H2", () => editor.chain().focus().toggleHeading({ level: 2 }).run(), editor.isActive("heading", { level: 2 }), "Heading 2")}
        {btn("H3", () => editor.chain().focus().toggleHeading({ level: 3 }).run(), editor.isActive("heading", { level: 3 }), "Heading 3")}
      </div>
      <div className="notes-toolbar-sep" />
      <div className="notes-toolbar-group">
        {btn("•", () => editor.chain().focus().toggleBulletList().run(), editor.isActive("bulletList"), "Bullet list")}
        {btn("1.", () => editor.chain().focus().toggleOrderedList().run(), editor.isActive("orderedList"), "Ordered list")}
        {btn("☐", () => editor.chain().focus().toggleTaskList().run(), editor.isActive("taskList"), "Task list")}
      </div>
      <div className="notes-toolbar-sep" />
      <div className="notes-toolbar-group">
        {btn("❝", () => editor.chain().focus().toggleBlockquote().run(), editor.isActive("blockquote"), "Blockquote")}
        {btn("—", () => editor.chain().focus().setHorizontalRule().run(), false, "Horizontal rule")}
      </div>
    </div>
  );
}
