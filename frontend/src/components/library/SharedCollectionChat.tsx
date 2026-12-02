import { useState } from "react";

interface SharedCollectionChatProps {
  collectionId: string;
  collectionName: string;
  onSubmit: (query: string, collectionId: string) => void;
}

export default function SharedCollectionChat({ collectionId, collectionName, onSubmit }: SharedCollectionChatProps) {
  const [query, setQuery] = useState("");

  return (
    <div className="shared-collection-chat">
      <form
        className="shared-collection-chat__form"
        onSubmit={(e) => {
          e.preventDefault();
          const trimmed = query.trim();
          if (trimmed) {
            onSubmit(trimmed, collectionId);
            setQuery("");
          }
        }}
      >
        <input
          className="shared-collection-chat__input"
          type="text"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={`Ask about "${collectionName}"\u2026`}
          aria-label={`Ask about ${collectionName}`}
        />
        <button className="shared-collection-chat__btn" type="submit" disabled={!query.trim()} title="Ask question">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><line x1="22" y1="2" x2="11" y2="13" /><polygon points="22 2 15 22 11 13 2 9 22 2" /></svg>
        </button>
      </form>
    </div>
  );
}
