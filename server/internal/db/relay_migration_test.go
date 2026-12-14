package db

import "testing"

func TestRelayMigrationOrder(t *testing.T) {
	d := openAt(t, "0030_channel_parts.sql")
	if err := migrate(d, "0032_owner_relays.sql"); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name='0032_owner_relays.sql'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='owner_relays' AND type='table'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='revoke_owner_relays'") != 0 {
		t.Fatal("0032 must create only the relay queue and leave 0031 for channel routes")
	}
	if err := migrate(d, "0033_revoke_owner_relays.sql"); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name='0033_revoke_owner_relays.sql'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='revoke_owner_relays' AND type='trigger'") != 1 {
		t.Fatal("0033 must install the revocation trigger")
	}
}
