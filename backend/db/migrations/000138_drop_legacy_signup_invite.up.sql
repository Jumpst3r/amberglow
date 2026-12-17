-- signup_invites held the one invite token before invite_links (000084),
-- which copied it as its "Default link". Nothing reads the table since, but
-- its row still holds that live invite token as issued. Remove it: the link
-- itself lives on in invite_links, hashed (000137).
DELETE FROM signup_invites;
