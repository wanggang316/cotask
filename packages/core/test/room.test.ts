import { describe, expect, it } from "vitest";
import { roomSchema } from "../src";

const baseRoom = {
  taskId: "task-1",
  status: "needs_input" as const,
  detail: "implementer waits for your answer",
  parked: "",
  run: null,
  roles: [],
  owner: null,
  workspace: null,
  lastSeq: 4,
};

describe("roomSchema pendingWorkerQuestions", () => {
  it("parses pendingWorkerQuestions with all required fields", () => {
    const parsed = roomSchema.parse({
      ...baseRoom,
      pendingWorkerQuestions: [
        {
          id: "wq-work-1234",
          role: "implementer",
          stepId: "work",
          question: "Should empty cells be quoted?",
          askedAt: "2026-12-30T00:00:00Z",
        },
      ],
    });
    expect(parsed.pendingWorkerQuestions).toEqual([
      {
        id: "wq-work-1234",
        role: "implementer",
        stepId: "work",
        question: "Should empty cells be quoted?",
        askedAt: "2026-12-30T00:00:00Z",
      },
    ]);
  });

  it("normalizes missing or null pendingWorkerQuestions to an empty array", () => {
    expect(roomSchema.parse(baseRoom).pendingWorkerQuestions).toEqual([]);
    expect(roomSchema.parse({ ...baseRoom, pendingWorkerQuestions: null }).pendingWorkerQuestions).toEqual([]);
  });
});
