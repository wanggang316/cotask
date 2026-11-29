-- cotask: the sessions of a user can end. A session token carries the epoch
-- of the user at the time of the sign-in; the server refuses a token of an
-- older epoch. The link of an identity that removes the password of an
-- account increments the epoch, so that the sessions of the password end.
ALTER TABLE users ADD COLUMN session_epoch INTEGER NOT NULL DEFAULT 0;
