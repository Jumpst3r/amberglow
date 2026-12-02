import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { clearListCache } from "../lib/listCache";
import { avatarSrc } from "../lib/avatar";

interface Props {
  name: string;
  avatarUrl: string;
  isAdmin: boolean;
}

export default function UserAvatar({ name, avatarUrl, isAdmin }: Props) {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();

  const handleLogout = () => {
    void clearListCache().finally(() => { window.location.href = "/api/auth/logout"; });
  };

  return (
    <div className="user-avatar">
      <button className="avatar-button" onClick={() => setOpen(!open)}>
        <img src={avatarSrc(avatarUrl)} alt={name} referrerPolicy="no-referrer" />
      </button>
      {open && (
        <div className="avatar-dropdown">
          <span className="avatar-name">{name}</span>
          {isAdmin && (
            <button onClick={() => { setOpen(false); navigate("/console"); }}>
              Console
            </button>
          )}
          <button onClick={handleLogout}>Logout</button>
        </div>
      )}
    </div>
  );
}
