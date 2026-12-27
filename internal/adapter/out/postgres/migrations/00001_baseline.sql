-- +goose Up
-- 基线：00001 到 00011 压缩成的一个迁移，建出的表结构和数据与依次执行它们一样。
-- 兼容上一个版本：上一个版本的数据库已经执行过 00001，goose 不再执行这个迁移，空的数据库只执行它
CREATE SCHEMA IF NOT EXISTS platform;

CREATE TABLE platform.workspace_plugins (
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    plugin_id      text NOT NULL,
    enabled        boolean NOT NULL,
    updated_at     timestamptz NOT NULL,
    actor_openid   text NOT NULL,
    PRIMARY KEY (workspace_kind, workspace_id, plugin_id)
);

CREATE TABLE platform.disabled_plugins (
    plugin_id    text PRIMARY KEY,
    disabled_at  timestamptz NOT NULL,
    actor_openid text NOT NULL
);

CREATE TABLE platform.banned_users (
    banned_at    timestamptz NOT NULL,
    openid       text PRIMARY KEY,
    actor_openid text NOT NULL
);

CREATE TABLE platform.llm_providers (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name          text NOT NULL UNIQUE,
    protocol      text NOT NULL CHECK (protocol IN ('anthropic', 'openai', 'google')),
    base_url      text NOT NULL,
    api_key       bytea NOT NULL,
    api_key_last4 text NOT NULL,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL
);

CREATE TABLE platform.llm_prices (
    provider_id    bigint NOT NULL REFERENCES platform.llm_providers (id) ON DELETE CASCADE,
    model          text NOT NULL,
    input          bigint NOT NULL CHECK (input BETWEEN 0 AND 1000000000000),
    output         bigint NOT NULL CHECK (output BETWEEN 0 AND 1000000000000),
    cache_read     bigint NOT NULL CHECK (cache_read BETWEEN 0 AND 1000000000000),
    cache_write    bigint NOT NULL CHECK (cache_write BETWEEN 0 AND 1000000000000),
    cache_write_1h bigint NOT NULL CHECK (cache_write_1h BETWEEN 0 AND 1000000000000),
    updated_at     timestamptz NOT NULL,
    PRIMARY KEY (provider_id, model)
);

CREATE TABLE platform.llm_catalog (
    protocol       text NOT NULL CHECK (protocol IN ('anthropic', 'openai', 'google')),
    model          text NOT NULL,
    input          bigint NOT NULL CHECK (input BETWEEN 0 AND 1000000000000),
    output         bigint NOT NULL CHECK (output BETWEEN 0 AND 1000000000000),
    cache_read     bigint NOT NULL CHECK (cache_read BETWEEN 0 AND 1000000000000),
    cache_write    bigint NOT NULL CHECK (cache_write BETWEEN 0 AND 1000000000000),
    cache_write_1h bigint NOT NULL CHECK (cache_write_1h BETWEEN 0 AND 1000000000000),
    tiers          jsonb NOT NULL,
    fetched_at     timestamptz NOT NULL,
    context_window bigint CHECK (context_window > 0),
    image_input    boolean,
    PRIMARY KEY (protocol, model)
);

CREATE TABLE platform.agent_personas (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    text       text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE platform.agent_settings (
    id                        boolean PRIMARY KEY DEFAULT true CHECK (id),
    provider_id               bigint REFERENCES platform.llm_providers (id),
    model                     text,
    model_context_window      bigint,
    model_max_output          bigint,
    model_efforts             text[],
    effort                    text,
    budget_tokens             integer NOT NULL DEFAULT 20000,
    keep_tokens               integer NOT NULL DEFAULT 4000,
    personal_budget_micro_usd bigint CHECK (personal_budget_micro_usd BETWEEN 0 AND 1000000000000),
    global_budget_micro_usd   bigint CHECK (global_budget_micro_usd BETWEEN 0 AND 1000000000000),
    compaction_provider_id    bigint REFERENCES platform.llm_providers (id),
    compaction_model          text,
    compaction_context_window bigint,
    compaction_max_output     bigint,
    compaction_efforts        text[],
    fallback_provider_id      bigint REFERENCES platform.llm_providers (id),
    fallback_model            text,
    fallback_context_window   bigint,
    fallback_max_output       bigint,
    fallback_efforts          text[],
    memory_digest             boolean NOT NULL DEFAULT true,
    model_verified            boolean NOT NULL DEFAULT true,
    compaction_verified       boolean NOT NULL DEFAULT true,
    fallback_verified         boolean NOT NULL DEFAULT true,
    persona_id                bigint REFERENCES platform.agent_personas (id),
    image_model               text NOT NULL DEFAULT 'gemini-nano-banana-2.1',
    image_provider_id         bigint REFERENCES platform.llm_providers (id)
);

INSERT INTO platform.agent_settings (id) VALUES (true);

CREATE TABLE platform.agent_entries (
    workspace_kind    text NOT NULL,
    workspace_id      text NOT NULL,
    seq               bigint NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('start', 'user', 'assistant', 'tool')),
    created_at        timestamptz NOT NULL,
    summary           text,
    first_kept_seq    bigint,
    messages          jsonb,
    protocol          text,
    provider_id       bigint,
    model             text,
    effort            text,
    raw               bytea,
    text              text,
    stop_reason       text,
    uses              jsonb,
    fingerprint       text,
    results           jsonb,
    recalls           jsonb,
    forgotten         bigint[],
    pruned_before_seq bigint,
    skills            jsonb,
    persona_id        bigint,
    task_updates      text[],
    PRIMARY KEY (workspace_kind, workspace_id, seq)
);

CREATE INDEX agent_entries_starts ON platform.agent_entries (workspace_kind, workspace_id, seq) WHERE kind = 'start';

CREATE TABLE platform.agent_usage (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind        text NOT NULL,
    workspace_id          text NOT NULL,
    provider_id           bigint NOT NULL,
    protocol              text NOT NULL,
    model                 text NOT NULL,
    purpose               text NOT NULL CHECK (purpose IN ('reply', 'compaction', 'tool', 'digest')),
    input_tokens          bigint NOT NULL,
    output_tokens         bigint NOT NULL,
    cache_read_tokens     bigint NOT NULL,
    cache_write_tokens    bigint NOT NULL,
    cache_write_1h_tokens bigint NOT NULL,
    cost_micro_usd        bigint,
    started_at            timestamptz NOT NULL,
    usage_incomplete      boolean NOT NULL DEFAULT false,
    openid                text NOT NULL
);

CREATE INDEX agent_usage_started ON platform.agent_usage (started_at);
CREATE INDEX agent_usage_unpriced ON platform.agent_usage (provider_id, protocol, model) WHERE cost_micro_usd IS NULL;

CREATE TABLE platform.tasks (
    id               bigserial PRIMARY KEY,
    revision         bigint NOT NULL DEFAULT 0,
    kind             text NOT NULL CHECK (kind IN ('develop', 'analyze')),
    target           text NOT NULL CHECK (target !~ '^-' AND target !~ '\s'),
    base             text NOT NULL CHECK (base = '' OR base ~ '^task/[1-9][0-9]*$'),
    text             text NOT NULL,
    workspace_kind   text NOT NULL,
    workspace_id     text NOT NULL,
    status           text NOT NULL CHECK (status IN ('pending', 'queued', 'running', 'succeeded', 'failed', 'canceled', 'timed_out', 'expired')),
    cancel_requested boolean NOT NULL DEFAULT false,
    lease_id         text UNIQUE,
    runner_id        text,
    lease_expires_at timestamptz,
    created_at       timestamptz NOT NULL,
    card_shown_at    timestamptz,
    confirmed_at     timestamptz,
    started_at       timestamptz,
    finished_at      timestamptz,
    progress         jsonb NOT NULL DEFAULT '{}',
    branch           text NOT NULL DEFAULT '' CHECK (branch = '' OR branch = 'task/' || id::text),
    commits          text[] NOT NULL DEFAULT '{}',
    answer           text NOT NULL DEFAULT '' CHECK (octet_length(answer) <= 1048576),
    cost_micro_usd   bigint NOT NULL DEFAULT 0,
    turns            bigint NOT NULL DEFAULT 0,
    duration_ms      bigint NOT NULL DEFAULT 0,
    openid           text NOT NULL,
    files_changed    bigint NOT NULL DEFAULT 0,
    lines_added      bigint NOT NULL DEFAULT 0,
    lines_deleted    bigint NOT NULL DEFAULT 0,
    patch_path       text NOT NULL DEFAULT '',
    failures         jsonb NOT NULL DEFAULT '[]'
);

CREATE INDEX tasks_unfinished ON platform.tasks (status, id) WHERE status IN ('pending', 'queued', 'running');

CREATE TABLE platform.task_messages (
    id              bigserial PRIMARY KEY,
    task_id         bigint NOT NULL REFERENCES platform.tasks (id),
    text            text NOT NULL,
    urgent          boolean NOT NULL,
    workspace_kind  text NOT NULL,
    workspace_id    text NOT NULL,
    reply_to        text,
    created_at      timestamptz NOT NULL,
    answered_at     timestamptz,
    answer          text NOT NULL DEFAULT '',
    source          text NOT NULL DEFAULT 'relay' CHECK (source IN ('relay', 'user')),
    web_key         text,
    UNIQUE (task_id, workspace_kind, workspace_id, reply_to)
);

CREATE UNIQUE INDEX task_messages_web_key ON platform.task_messages (task_id, workspace_kind, workspace_id, web_key) WHERE web_key IS NOT NULL;

CREATE TABLE platform.task_questions (
    id              bigserial PRIMARY KEY,
    task_id         bigint NOT NULL REFERENCES platform.tasks (id),
    text            text NOT NULL,
    asked_at        timestamptz NOT NULL,
    answer          text NOT NULL DEFAULT '',
    answered_at     timestamptz,
    superseded_at   timestamptz,
    CONSTRAINT task_questions_check1 CHECK (answered_at IS NULL OR superseded_at IS NULL)
);

CREATE UNIQUE INDEX task_questions_pending ON platform.task_questions (task_id) WHERE answered_at IS NULL AND superseded_at IS NULL;

CREATE TABLE platform.runners (
    id           text PRIMARY KEY,
    version      text NOT NULL,
    repos        text[] NOT NULL,
    last_seen_at timestamptz NOT NULL
);

CREATE TABLE platform.agent_queue (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    openid         text NOT NULL,
    nickname       text NOT NULL,
    text           text NOT NULL,
    reply_to       text,
    received_at    timestamptz NOT NULL,
    super_user     boolean NOT NULL DEFAULT false,
    role           text NOT NULL DEFAULT '',
    voices         text[],
    quote          jsonb,
    images         jsonb,
    UNIQUE (workspace_kind, workspace_id, reply_to)
);

CREATE TABLE platform.agent_chat (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    nickname       text NOT NULL,
    text           text NOT NULL,
    voices         text[],
    images         jsonb,
    quote          jsonb,
    received_at    timestamptz NOT NULL,
    super_user     boolean NOT NULL,
    openid         text NOT NULL
);

CREATE INDEX agent_chat_workspace ON platform.agent_chat (workspace_kind, workspace_id, id);

CREATE TABLE platform.agent_runs (
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    owner          text,
    lease_until    timestamptz,
    turn_seq       bigint,
    resumes        integer NOT NULL DEFAULT 0,
    stop           text CHECK (stop IN ('stop', 'reset')),
    task_id        bigint,
    answering      boolean NOT NULL DEFAULT false,
    openids        text[] NOT NULL,
    PRIMARY KEY (workspace_kind, workspace_id),
    FOREIGN KEY (workspace_kind, workspace_id, turn_seq) REFERENCES platform.agent_entries (workspace_kind, workspace_id, seq),
    CHECK ((owner IS NULL) = (lease_until IS NULL)),
    CHECK (turn_seq IS NOT NULL OR (resumes = 0 AND stop IS NULL AND task_id IS NULL AND NOT answering))
);

CREATE TABLE platform.agent_hourly_asks (
    hour   timestamptz NOT NULL,
    asks   integer NOT NULL,
    openid text NOT NULL,
    PRIMARY KEY (openid, hour)
);

CREATE TABLE platform.agent_message_index (
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    seq            bigint NOT NULL,
    part           integer NOT NULL,
    kind           text NOT NULL CHECK (kind IN ('addressed', 'chat', 'answer')),
    nickname       text NOT NULL,
    sent_at        timestamptz NOT NULL,
    text           text NOT NULL,
    tokens         tsvector NOT NULL,
    openid         text NOT NULL,
    PRIMARY KEY (workspace_kind, workspace_id, seq, part)
);

CREATE INDEX agent_message_index_tokens ON platform.agent_message_index USING gin (tokens);
CREATE INDEX agent_message_index_openid ON platform.agent_message_index (openid);

CREATE TABLE platform.agent_memories (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    scope          text NOT NULL CHECK (scope IN ('global', 'workspace', 'person')),
    workspace_kind text,
    workspace_id   text,
    content        text NOT NULL,
    author_name    text NOT NULL,
    source         text NOT NULL CHECK (source IN ('tool', 'command', 'digest')),
    created_at     timestamptz NOT NULL,
    subject_openid text,
    author_openid  text NOT NULL,
    CHECK ((scope = 'global') = (workspace_kind IS NULL)),
    CHECK ((workspace_kind IS NULL) = (workspace_id IS NULL)),
    CONSTRAINT agent_memories_subject_openid_check CHECK ((scope = 'person') = (subject_openid IS NOT NULL))
);

CREATE INDEX agent_memories_workspace ON platform.agent_memories (workspace_kind, workspace_id);
CREATE INDEX agent_memories_global ON platform.agent_memories (id) WHERE scope = 'global';
CREATE INDEX agent_memories_subject_openid ON platform.agent_memories (subject_openid);

CREATE TABLE platform.agent_memory_optout (
    created_at timestamptz NOT NULL,
    openid     text PRIMARY KEY
);

CREATE TABLE platform.agent_memory_digests (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    from_seq       bigint NOT NULL,
    to_seq         bigint NOT NULL,
    attempts       integer NOT NULL DEFAULT 0,
    done           text[] NOT NULL DEFAULT '{}',
    due_at         timestamptz NOT NULL DEFAULT now(),
    created_at     timestamptz NOT NULL,
    openid         text NOT NULL,
    CHECK (from_seq <= to_seq)
);

CREATE INDEX agent_memory_digests_workspace ON platform.agent_memory_digests (workspace_kind, workspace_id, id);

CREATE TABLE platform.agent_memory_floors (
    scope          text NOT NULL CHECK (scope IN ('workspace', 'person')),
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    since          timestamptz NOT NULL,
    openid         text NOT NULL,
    PRIMARY KEY (scope, workspace_kind, workspace_id, openid)
);

CREATE TABLE platform.member_nicknames (
    nickname   text NOT NULL,
    updated_at timestamptz NOT NULL,
    openid     text PRIMARY KEY
);

CREATE TABLE platform.member_avatars (
    url        text NOT NULL,
    updated_at timestamptz NOT NULL,
    openid     text PRIMARY KEY
);

CREATE TABLE platform.workspace_names (
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    name           text NOT NULL,
    fetched_at     timestamptz NOT NULL,
    PRIMARY KEY (workspace_kind, workspace_id)
);

CREATE TABLE platform.workspace_members (
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    role           text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    last_seen_at   timestamptz NOT NULL,
    openid         text NOT NULL,
    PRIMARY KEY (workspace_kind, workspace_id, openid)
);

CREATE INDEX workspace_members_openid ON platform.workspace_members (openid, last_seen_at);

CREATE TABLE platform.image_theme (
    id       boolean PRIMARY KEY DEFAULT true CHECK (id),
    template text NOT NULL,
    palette  text
);

CREATE TABLE platform.shared_documents (
    token      text PRIMARY KEY,
    title      text NOT NULL,
    markdown   text NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE TABLE platform.plugin_jobs (
    plugin_id   text NOT NULL,
    job         text NOT NULL,
    next_run_at timestamptz NOT NULL,
    PRIMARY KEY (plugin_id, job)
);

CREATE TABLE platform.once_claims (
    key        text PRIMARY KEY,
    expires_at timestamptz NOT NULL
);

CREATE TABLE platform.bot_store (
    key        text PRIMARY KEY,
    value      bytea NOT NULL,
    expires_at timestamptz
);

CREATE TABLE platform.web_accounts (
    openid                text PRIMARY KEY,
    password_hash         text NOT NULL,
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    account_name          text,
    account_key           text UNIQUE,
    must_change_password  boolean NOT NULL DEFAULT false,
    password_generated_at timestamptz,
    CHECK ((account_name IS NULL) = (account_key IS NULL))
);

CREATE TABLE platform.web_sessions (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_hash   bytea NOT NULL UNIQUE,
    openid       text NOT NULL REFERENCES platform.web_accounts (openid) ON DELETE CASCADE,
    user_agent   text NOT NULL,
    created_at   timestamptz NOT NULL,
    last_used_at timestamptz NOT NULL
);

CREATE INDEX web_sessions_openid ON platform.web_sessions (openid);
CREATE INDEX web_sessions_last_used_at ON platform.web_sessions (last_used_at);

CREATE TABLE platform.web_attempts (
    key        text PRIMARY KEY,
    attempts   integer NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE TABLE platform.web_password_resets (
    token         text PRIMARY KEY,
    openid        text NOT NULL,
    password_hash text NOT NULL,
    code          text NOT NULL,
    expires_at    timestamptz NOT NULL
);

CREATE TABLE platform.mcp_servers (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name               text NOT NULL UNIQUE,
    description        text NOT NULL,
    url                text NOT NULL,
    headers            bytea NOT NULL,
    super_user_only    boolean NOT NULL,
    allow_http         boolean NOT NULL,
    skipped_tools      integer NOT NULL DEFAULT 0,
    first_skipped_tool text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL,
    refreshed_at       timestamptz,
    refresh_error      text NOT NULL DEFAULT '',
    refresh_failed_at  timestamptz,
    enabled            boolean NOT NULL DEFAULT false
);

CREATE TABLE platform.mcp_tools (
    server_id  bigint NOT NULL REFERENCES platform.mcp_servers (id) ON DELETE CASCADE,
    name       text NOT NULL,
    definition text NOT NULL,
    PRIMARY KEY (server_id, name)
);

CREATE TABLE platform.skills (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name         text NOT NULL UNIQUE,
    description  text NOT NULL,
    skill_md     text NOT NULL,
    hash         text NOT NULL,
    enabled      boolean NOT NULL DEFAULT false,
    saved_at     timestamptz NOT NULL,
    actor_openid text NOT NULL
);

CREATE TABLE platform.skill_files (
    skill_id bigint NOT NULL REFERENCES platform.skills (id) ON DELETE CASCADE,
    path     text NOT NULL,
    content  text NOT NULL,
    PRIMARY KEY (skill_id, path)
);

CREATE TABLE platform.tool_keys (
    tool          text PRIMARY KEY,
    api_key       bytea NOT NULL,
    api_key_last4 text NOT NULL,
    service       text NOT NULL DEFAULT 'tavily'
);

CREATE TABLE platform.alert_mailbox (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    smtp_addr  text NOT NULL,
    username   text NOT NULL,
    password   bytea NOT NULL,
    recipients text[] NOT NULL
);

CREATE TABLE platform.websites (
    url            text PRIMARY KEY,
    service        text NOT NULL,
    site_id        text NOT NULL,
    workspace_kind text NOT NULL,
    workspace_id   text NOT NULL,
    expires_at     timestamptz NOT NULL
);
