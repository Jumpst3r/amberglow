import { useEffect, useState } from "react";
import { useParams, useNavigate, Link } from "react-router-dom";
import { acceptShareLink } from "../lib/sharing";

export default function ShareAcceptPage({ onJoined }: { onJoined?: () => void } = {}) {
  const { token } = useParams<{ token: string }>();
  const navigate = useNavigate();
  const [status, setStatus] = useState<"loading" | "success" | "error">("loading");
  const [message, setMessage] = useState("");
  const [collectionName, setCollectionName] = useState("");
  const [collectionId, setCollectionId] = useState("");
  const [permission, setPermission] = useState("");

  useEffect(() => {
    if (!token) {
      setStatus("error");
      setMessage("Invalid share link.");
      return;
    }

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
          setMessage("This share link is invalid, has been revoked, or you already own this collection.");
        }
      })
      .catch(() => {
        setStatus("error");
        setMessage("Try the link again.");
      });
  }, [token, navigate]);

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
        {status === "loading" && (
          <div className="share-accept__loading">
            <span className="spinner" />
            <p>Joining collection…</p>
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
