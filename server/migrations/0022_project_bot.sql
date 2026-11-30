-- cotask: each project can have a bot, an agent that manages the project.
--
-- The bot is an agent of the team, set on the project like the owner. The
-- people of the team talk to it in the channel of the project. The engine
-- keeps one session of the bot for each project; its state is a row of
-- project_bots. A job of the bot has no task: it names its project.

BEGIN;

ALTER TABLE projects ADD COLUMN bot_agent_id TEXT;
-- bot_since: when the project got its bot. The bot does not read older events.
ALTER TABLE projects ADD COLUMN bot_since TEXT;

-- The channel of a project: messages of people and of the bot, what the bot
-- did, the notices that wake it, and its proposals.
CREATE TABLE project_events (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    type       TEXT NOT NULL,
    payload    TEXT NOT NULL DEFAULT '{}', -- JSON
    created_at TEXT NOT NULL,
    PRIMARY KEY (project_id, seq)
);

-- The state of the bot of a project: its session, what it read, its turn
-- counts. JSON, owned by the engine.
CREATE TABLE project_bots (
    project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    state      TEXT NOT NULL DEFAULT '{}',
    updated_at TEXT NOT NULL
);

-- A job of the bot names its project, and the person whose message woke it.
ALTER TABLE agent_tasks ADD COLUMN project_id TEXT REFERENCES projects(id) ON DELETE CASCADE;
ALTER TABLE agent_tasks ADD COLUMN requester_id TEXT;

-- A task that the bot created wakes the bot when it ends.
ALTER TABLE tasks ADD COLUMN via_bot INTEGER NOT NULL DEFAULT 0;

COMMIT;
