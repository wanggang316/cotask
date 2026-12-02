-- cotask: the kind of a machine, as its daemon reports it each time it
-- registers: macbook, mac-mini, imac, mac-studio, mac-pro, mac, laptop, pc or
-- server. device_os is macos, linux or windows. Empty means that the daemon
-- is older or did not know; the apps then show a generic machine.
ALTER TABLE runtimes ADD COLUMN device_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE runtimes ADD COLUMN device_os TEXT NOT NULL DEFAULT '';
