import { useEffect, useState } from "react";
import { useParams, useNavigate, Link } from "react-router-dom";
import { acceptShareLink, fetchSharePreview, type SharePreview } from "../lib/sharing";

export default function ShareAcceptPage({ onJoined }: { onJoined?: () => void } = {}) {
  const { token } = useParams<{ token: string }>();
  const navigate = useNavigate();
  // Opening a link only shows what it offers; joining takes a click, so a
  // link someone else opens for you (a redirect, an embedded page) cannot
  // make you a member of their collection.
  const [status, setStatus] = useState<"loading" | "confirm" | "joining" | "success" | "error">("loading");
  const [message, setMessage] = useState("");
  const [preview, setPreview] = useState<SharePreview | null>(null);
  const [collectionName, setCollectionName] = useState("");
  const [collectionId, setCollectionId] = useState("");
  const [permission, setPermission] = useState("");

  useEffect(() => {
    if (!token) {
      setStatus("error");
      setMessage("Invalid share link.");
      return;
    }
    let cancelled = false;
    fetchSharePreview(token)
      .then((p) => {
        if (cancelled) return;
        if (p) {
          setPreview(p);
          setStatus("confirm");
        } else {
          setStatus("error");
          setMessage("This share link is invalid, has expired or has been revoked.");
        }
      })
      .catch(() => {
        if (cancelled) return;
        setStatus("error");
        setMessage("Try the link again.");
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  const join = () => {
    if (!token) return;
    setStatus("joining");
    acceptShareLink(token)
      .then((result) => {
        if (result) {
          onJoined?.();
          setStatus("success");
          setCollectionName(result.name);
          setCollectionId(result.id);
          setPermission(result.permission);
          setMessage(result.permission === "write" ? "You can read it, ask about it and add papers to it." : "You can read it and ask about it.");
        } else {
          setStatus("error");
          setMessage("This share link is invalid or has been revoked, the owner removed you from this collection, or you already own it.");
        }
      })
      .catch(() => {
        setStatus("error");
        setMessage("Try the link again.");
      });
  };

  const openCollection = () => {
    if (!collectionId) return;
    navigate("/library", {
      replace: true,
      state: { workspaceScope: `shared:${collectionId}` },
    });
  };

  const askCollection = () => {
    if (!collectionId) return;
    navigate("/conversation/pending", {
      replace: true,
      state: {
        kind: "pending",
        query: `What are the main contributions of the papers in ${collectionName}?`,
        collectionId,
      },
    });
  };

  const addMaterial = () => {
    if (!collectionId) return;
    navigate("/library", {
      replace: true,
      state: { workspaceScope: `shared:${collectionId}`, workspaceImportMode: "pdf" },
    });
  };

  return (
    <main className="main share-accept-page">
      <div className="share-accept">
        {(status === "loading" || status === "joining") && (
          <div className="share-accept__loading">
            <span className="spinner" />
            <p>{status === "joining" ? "Joining collection…" : "Opening share link…"}</p>
          </div>
        )}
        {status === "confirm" && preview && (
          <div className="share-accept__success">
            <h2>Join "{preview.collection_name}"?</h2>
            <p>
              {preview.owner_name} shared this collection
              {preview.document_count > 0 && <> of {preview.document_count} {preview.document_count === 1 ? "paper" : "papers"}</>}
              {" "}with {preview.permission === "write" ? "read and write" : "read"} access. Its owner and members will see your name and avatar.
            </p>
            {preview.note && <p className="share-accept__note">{preview.note}</p>}
            <div className="share-accept__actions">
              <button className="share-accept__btn share-accept__btn--primary" onClick={join}>
                Join collection
              </button>
              <button className="share-accept__btn share-accept__btn--quiet" onClick={() => navigate("/library")}>
                Not now
              </button>
            </div>
          </div>
        )}
        {status === "success" && (
          <div className="share-accept__success">
            <h2>You joined "{collectionName}"</h2>
            <p>{message}</p>
            <div className="share-accept__actions">
              <button className="share-accept__btn share-accept__btn--primary" onClick={openCollection}>
                Browse collection
              </button>
              <button className="share-accept__btn share-accept__btn--quiet" onClick={askCollection}>
                Ask a question
              </button>
              {permission === "write" && (
                <button className="share-accept__btn share-accept__btn--quiet" onClick={addMaterial}>
                  Add material
                </button>
              )}
              <Link to="/mcp" className="share-accept__btn share-accept__btn--quiet">
                Connect your agent
              </Link>
            </div>
          </div>
        )}
        {status === "error" && (
          <div className="share-accept__error">
            <div className="share-accept__icon share-accept__icon--error" aria-hidden="true">
              <svg width="32" height="32" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                <circle cx="12" cy="12" r="10" />
                <line x1="15" y1="9" x2="9" y2="15" />
                <line x1="9" y1="9" x2="15" y2="15" />
              </svg>
            </div>
            <h2>Couldn't join this collection</h2>
            <p>{message}</p>
            <button className="share-accept__btn" onClick={() => navigate("/library")}>
              Go to Library
            </button>
          </div>
        )}
      </div>
    </main>
  );
}
