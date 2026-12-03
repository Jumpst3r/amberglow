/// <reference types="office-js" />
import { AuthError, createApi } from "./api";
import { CONNECT_PATH, parseDialogMessage, wordHost } from "./hosts/word";
import { syncDocument, unlinkDocument } from "./sync";

// The ribbon's one-click commands. Word loads this page out of sight and
// calls the functions by the names the manifest gives them. Each must call
// event.completed(), or Word shows the command as running for ever.

/** Tells the person something went wrong: function commands have no pane. */
function notify(text: string) {
  const url = `${window.location.origin}${CONNECT_PATH}?message=${encodeURIComponent(text)}`;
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
  } catch (err) {
    notify(err instanceof Error && err.message ? err.message : "Something went wrong.");
  }
}

async function withApi(action: (api: ReturnType<typeof createApi>) => Promise<unknown>) {
  const token = await wordHost.getToken();
  if (!token) {
    notify("Open Amberglow from the ribbon and sign in first.");
    return;
  }
  try {
    await action(createApi(token));
  } catch (err) {
    if (err instanceof AuthError) {
      await wordHost.setToken(null);
      notify("Your connection to Amberglow expired or was revoked. Open Amberglow from the ribbon and sign in again.");
    } else {
      notify(err instanceof Error && err.message ? err.message : "Something went wrong.");
    }
  }
}

function command(fn: () => Promise<void>) {
  return (event: Office.AddinCommands.Event) => {
    fn().finally(() => event.completed());
  };
}

const commands: Record<string, (event: Office.AddinCommands.Event) => void> = {
  refreshCitations: command(() => withApi((api) => syncDocument(wordHost, api, { fetch: true }))),
  updateBibliography: command(() => withApi((api) => syncDocument(wordHost, api, { fetch: true, createBibliography: true }))),
  unlinkCitations: command(unlink),
};

Office.onReady(() => {
  for (const [name, fn] of Object.entries(commands)) {
    if (Office.actions?.associate) Office.actions.associate(name, fn);
    // Older hosts look the function up on the page's global scope.
    (window as unknown as Record<string, unknown>)[name] = fn;
  }
});
