/// <reference types="office-js" />
import { AuthError, createApi } from "./api";
import { dialogNoticeCodeFor, type DialogNoticeCode } from "./dialogNotices";
import { CONNECT_PATH, parseDialogMessage, wordHost } from "./hosts/word";
import { announce } from "./commandNews";
import { syncDocument, unlinkDocument } from "./sync";
import { plural } from "./ui-helpers";

// The ribbon's one-click commands. Word loads this page out of sight and
// calls the functions by the names the manifest gives them. Each must call
// event.completed(), or Word shows the command as running for ever.

/** Tells the person something went wrong: function commands have no pane.
 *  The dialog takes a code, not text, and shows the message it stands for. */
function notify(code: DialogNoticeCode) {
  const url = `${window.location.origin}${CONNECT_PATH}?message=${encodeURIComponent(code)}`;
  Office.context.ui.displayDialogAsync(url, { height: 30, width: 30, promptBeforeOpen: false }, (r) => {
    if (r.status !== Office.AsyncResultStatus.Succeeded) return;
    const dialog = r.value;
    dialog.addEventHandler(Office.EventType.DialogMessageReceived, () => dialog.close());
  });
}

/** Asks before acting, in a small dialog; resolves whether the person agreed. */
function confirmFirst(kind: "unlink"): Promise<boolean> {
  const url = `${window.location.origin}${CONNECT_PATH}?confirm=${kind}`;
  return new Promise((resolve) => {
    Office.context.ui.displayDialogAsync(url, { height: 32, width: 30, promptBeforeOpen: false }, (r) => {
      if (r.status !== Office.AsyncResultStatus.Succeeded) {
        resolve(false);
        return;
      }
      const dialog = r.value;
      dialog.addEventHandler(Office.EventType.DialogMessageReceived, (arg) => {
        const message = "message" in arg ? parseDialogMessage(arg.message, arg.origin) : null;
        dialog.close();
        resolve(message?.type === "confirm");
      });
      dialog.addEventHandler(Office.EventType.DialogEventReceived, () => resolve(false));
    });
  });
}

async function unlink() {
  if (!(await confirmFirst("unlink"))) return;
  try {
    await unlinkDocument(wordHost);
    announce({ text: "Citations are now plain text. Undo in your editor to bring them back." });
  } catch (err) {
    notify(dialogNoticeCodeFor(err));
  }
}

async function withApi(action: (api: ReturnType<typeof createApi>) => Promise<unknown>) {
  const token = await wordHost.getToken();
  if (!token) {
    notify("sign-in-first");
    return;
  }
  try {
    await action(createApi(token));
  } catch (err) {
    if (err instanceof AuthError) {
      await wordHost.setToken(null);
      notify("expired");
    } else {
      notify(dialogNoticeCodeFor(err));
    }
  }
}

function command(fn: () => Promise<void>) {
  return (event: Office.AddinCommands.Event) => {
    fn().finally(() => event.completed());
  };
}

const commands: Record<string, (event: Office.AddinCommands.Event) => void> = {
  refreshCitations: command(() => withApi(async (api) => {
    const r = await syncDocument(wordHost, api, { fetch: true });
    announce({ text: `Updated ${plural(r.citations, "citation")}.` });
  })),
  updateBibliography: command(() => withApi(async (api) => {
    const existed = await wordHost.hasBibliography();
    await syncDocument(wordHost, api, { fetch: true, createBibliography: true });
    announce({ text: `Bibliography ${existed ? "updated" : "inserted"}.` });
  })),
  unlinkCitations: command(unlink),
};

Office.onReady(() => {
  for (const [name, fn] of Object.entries(commands)) {
    if (Office.actions?.associate) Office.actions.associate(name, fn);
    // Older hosts look the function up on the page's global scope.
    (window as unknown as Record<string, unknown>)[name] = fn;
  }
});
