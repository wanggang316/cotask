import { useEffect, useState } from "react";
import { BookOpen, Brain, Plus, Trash2 } from "lucide-react";
import { Modal } from "@/components/ui/Modal";
import { Button } from "@/components/ui/Button";
import { FieldLabel, Input, Textarea } from "@/components/ui/Field";
import {
  useAddBotMemoryFact,
  useBotCharter,
  useBotMemory,
  useBotMemoryTopic,
  useDeleteBotMemoryTopic,
  useForgetBotMemoryFact,
  useUpdateBotCharter,
  useUpsertBotMemoryTopic,
} from "@/hooks/botQueries";
import { usePermissions } from "@/hooks/teamQueries";
import { cn } from "@/lib/cn";

export function BotProfileModal({
  projectId,
  initialTab = "charter",
  onClose,
}: {
  projectId: string;
  initialTab?: "charter" | "memory";
  onClose: () => void;
}) {
  const [tab, setTab] = useState<"charter" | "memory">(initialTab);
  const { canManageTeam } = usePermissions();

  return (
    <Modal open onClose={onClose} width="max-w-2xl" title="Bot charter & memory">
      <div className="flex flex-col gap-4">
        <div
          role="tablist"
          className="inline-flex self-start rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-bg)]/40 p-0.5"
        >
          <button
            type="button"
            role="tab"
            aria-selected={tab === "charter"}
            onClick={() => setTab("charter")}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-sm)] px-3 text-[12.5px] font-medium focus-ring",
              tab === "charter"
                ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
                : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
            )}
          >
            <BookOpen size={13} />
            Charter
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "memory"}
            onClick={() => setTab("memory")}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-[var(--radius-sm)] px-3 text-[12.5px] font-medium focus-ring",
              tab === "memory"
                ? "bg-[var(--color-elevated)] text-[var(--color-fg-strong)] shadow-sm"
                : "text-[var(--color-muted)] hover:text-[var(--color-fg)]",
            )}
          >
            <Brain size={13} />
            Memory
          </button>
        </div>

        {tab === "charter" ? (
          <CharterTab projectId={projectId} canEdit={canManageTeam} />
        ) : (
          <MemoryTab projectId={projectId} />
        )}
      </div>
    </Modal>
  );
}

function CharterTab({ projectId, canEdit }: { projectId: string; canEdit: boolean }) {
  const charter = useBotCharter(projectId);
  const update = useUpdateBotCharter(projectId);
  const [purpose, setPurpose] = useState("");
  const [howIWork, setHowIWork] = useState("");
  const [neverRules, setNeverRules] = useState("");

  useEffect(() => {
    if (!charter.data) return;
    setPurpose(charter.data.purpose);
    setHowIWork(charter.data.howIWork);
    setNeverRules(charter.data.neverRules);
  }, [charter.data]);

  const changed =
    !!charter.data &&
    (purpose !== charter.data.purpose ||
      howIWork !== charter.data.howIWork ||
      neverRules !== charter.data.neverRules);

  if (charter.isLoading) {
    return <p className="text-[12.5px] text-[var(--color-faint)]">Loading charter…</p>;
  }

  return (
    <form
      className="flex flex-col gap-3.5"
      onSubmit={(e) => {
        e.preventDefault();
        if (canEdit && changed && !update.isPending) {
          update.mutate({ purpose, howIWork, neverRules });
        }
      }}
    >
      <div>
        <FieldLabel>Purpose</FieldLabel>
        <Input
          value={purpose}
          disabled={!canEdit}
          onChange={(e) => setPurpose(e.target.value)}
          placeholder="One sentence describing what this bot owns for the project"
        />
      </div>
      <div>
        <FieldLabel>How I work</FieldLabel>
        <Textarea
          rows={4}
          value={howIWork}
          disabled={!canEdit}
          onChange={(e) => setHowIWork(e.target.value)}
          placeholder="Where the bot looks, where it reports, and standing team habits"
        />
      </div>
      <div>
        <FieldLabel>Never</FieldLabel>
        <Textarea
          rows={3}
          value={neverRules}
          disabled={!canEdit}
          onChange={(e) => setNeverRules(e.target.value)}
          placeholder="Hard guardrails the bot must never violate (changes by the bot require admin approval)"
        />
      </div>
      <div className="flex items-center justify-between gap-2 pt-1">
        <span className="text-[11.5px] text-[var(--color-faint)]">
          Charter v{charter.data?.version ?? 1}
          {!canEdit && " · Only team owners or admins can edit directly."}
        </span>
        {canEdit && (
          <Button type="submit" variant="primary" size="sm" disabled={!changed || update.isPending}>
            Save charter
          </Button>
        )}
      </div>
      {update.error && <p className="text-[12px] text-[var(--color-danger-fg)]">{update.error.message}</p>}
    </form>
  );
}

function MemoryTab({ projectId }: { projectId: string }) {
  const memory = useBotMemory(projectId);
  const addFact = useAddBotMemoryFact(projectId);
  const forgetFact = useForgetBotMemoryFact(projectId);
  const upsertTopic = useUpsertBotMemoryTopic(projectId);
  const deleteTopic = useDeleteBotMemoryTopic(projectId);

  const [newFact, setNewFact] = useState("");
  const [selectedSlug, setSelectedSlug] = useState<string | null>(null);
  const [creatingTopic, setCreatingTopic] = useState(false);
  const [topicSlug, setTopicSlug] = useState("");
  const [topicTitle, setTopicTitle] = useState("");
  const [topicContent, setTopicContent] = useState("");

  const activeTopic = useBotMemoryTopic(projectId, selectedSlug);
  useEffect(() => {
    if (!activeTopic.data) return;
    setTopicSlug(activeTopic.data.slug);
    setTopicTitle(activeTopic.data.title);
    setTopicContent(activeTopic.data.content);
  }, [activeTopic.data]);

  const facts = memory.data?.facts ?? [];
  const topics = memory.data?.topics ?? [];
  const error = addFact.error ?? forgetFact.error ?? upsertTopic.error ?? deleteTopic.error;

  return (
    <div className="flex flex-col gap-5">
      <section className="flex flex-col gap-2">
        <div className="flex items-baseline justify-between">
          <h3 className="text-[12px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
            Durable facts ({facts.length})
          </h3>
          <span className="text-[11px] text-[var(--color-faint)]">No secrets or live task status</span>
        </div>
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            const clean = newFact.trim();
            if (!clean || addFact.isPending) return;
            addFact.mutate(clean, { onSuccess: () => setNewFact("") });
          }}
        >
          <Input
            value={newFact}
            onChange={(e) => setNewFact(e.target.value)}
            placeholder="Add a dated project fact…"
            aria-label="New memory fact"
          />
          <Button type="submit" variant="primary" size="sm" disabled={!newFact.trim() || addFact.isPending}>
            <Plus size={14} />
            Remember
          </Button>
        </form>
        {facts.length === 0 ? (
          <p className="py-2 text-[12px] text-[var(--color-faint)]">No facts stored yet.</p>
        ) : (
          <ul className="max-h-[200px] divide-y divide-[var(--color-hairline)] overflow-y-auto rounded-[var(--radius-md)] border border-[var(--color-border)]">
            {facts.map((f) => (
              <li key={f.id} className="flex items-start gap-2 px-3 py-2 text-[12.5px]">
                <span className="shrink-0 font-mono text-[11px] text-[var(--color-faint)]">
                  {f.createdAt.slice(0, 10)}
                </span>
                <span className="min-w-0 flex-1 text-[var(--color-fg)]">{f.content}</span>
                <button
                  type="button"
                  disabled={forgetFact.isPending}
                  onClick={() => forgetFact.mutate({ factId: f.id })}
                  aria-label={`Forget fact ${f.id}`}
                  title="Forget"
                  className="rounded-[var(--radius-sm)] p-1 text-[var(--color-faint)] hover:bg-[var(--color-elevated)] hover:text-[var(--color-danger-fg)] focus-ring"
                >
                  <Trash2 size={12} />
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-[12px] font-semibold uppercase tracking-[0.06em] text-[var(--color-faint)]">
            Topic notes ({topics.length})
          </h3>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => {
              setSelectedSlug(null);
              setCreatingTopic(true);
              setTopicSlug("");
              setTopicTitle("");
              setTopicContent("");
            }}
          >
            <Plus size={13} />
            New topic
          </Button>
        </div>

        {topics.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {topics.map((t) => (
              <button
                key={t.slug}
                type="button"
                onClick={() => {
                  setCreatingTopic(false);
                  setSelectedSlug(t.slug);
                }}
                className={cn(
                  "rounded-full border px-2.5 py-1 text-[12px] transition-colors focus-ring",
                  selectedSlug === t.slug
                    ? "border-[var(--color-accent)] bg-[var(--color-elevated)] text-[var(--color-fg-strong)]"
                    : "border-[var(--color-border)] text-[var(--color-muted)] hover:text-[var(--color-fg)]",
                )}
              >
                {t.title} <span className="font-mono text-[10.5px] opacity-60">({t.slug})</span>
              </button>
            ))}
          </div>
        )}

        {(creatingTopic || selectedSlug) && (
          <form
            className="flex flex-col gap-2 rounded-[var(--radius-md)] border border-[var(--color-border)] p-3"
            onSubmit={(e) => {
              e.preventDefault();
              if (!topicSlug.trim() || !topicContent.trim() || upsertTopic.isPending) return;
              upsertTopic.mutate(
                { slug: topicSlug.trim(), title: topicTitle.trim(), content: topicContent },
                {
                  onSuccess: (saved) => {
                    setCreatingTopic(false);
                    setSelectedSlug(saved.slug);
                  },
                },
              );
            }}
          >
            <div className="grid grid-cols-2 gap-2">
              <Input
                value={topicSlug}
                disabled={!creatingTopic}
                onChange={(e) => setTopicSlug(e.target.value)}
                placeholder="slug (e.g. deploy-rules)"
                aria-label="Topic slug"
              />
              <Input
                value={topicTitle}
                onChange={(e) => setTopicTitle(e.target.value)}
                placeholder="Title"
                aria-label="Topic title"
              />
            </div>
            <Textarea
              rows={4}
              value={topicContent}
              onChange={(e) => setTopicContent(e.target.value)}
              placeholder="Markdown topic notes…"
              aria-label="Topic content"
            />
            <div className="flex items-center gap-2">
              <Button
                type="submit"
                variant="primary"
                size="sm"
                disabled={!topicSlug.trim() || !topicContent.trim() || upsertTopic.isPending}
              >
                Save topic
              </Button>
              {selectedSlug && (
                <Button
                  type="button"
                  variant="danger"
                  size="sm"
                  disabled={deleteTopic.isPending}
                  onClick={() =>
                    deleteTopic.mutate(selectedSlug, {
                      onSuccess: () => setSelectedSlug(null),
                    })
                  }
                >
                  Delete
                </Button>
              )}
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => {
                  setCreatingTopic(false);
                  setSelectedSlug(null);
                }}
              >
                Close
              </Button>
            </div>
          </form>
        )}
      </section>

      {error && <p className="text-[12px] text-[var(--color-danger-fg)]">{error.message}</p>}
    </div>
  );
}
