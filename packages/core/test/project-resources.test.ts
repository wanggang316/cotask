import { describe, expect, it, vi } from "vitest";
import { ApiClient, buildTaskQuery, projectResourceSchema, projectSchema, taskSchema } from "../src";

describe("projectResourceSchema", () => {
  it("parses git_repo and normalizes optional fields", () => {
    const parsed = projectResourceSchema.parse({
      id: "res-1",
      projectId: "proj-1",
      kind: "git_repo",
      name: "monorepo",
      repoUrl: "https://github.com/acme/mono",
      baseBranch: "main",
      sparsePaths: ["services/api", "libs/core"],
      executionMode: "worktree",
      isPrimary: true,
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    });
    expect(parsed.userId).toBeNull();
    expect(parsed.daemonId).toBeNull();
    expect(parsed.localPath).toBe("");
    expect(parsed.sparsePaths).toEqual(["services/api", "libs/core"]);
    expect(parsed.isPrimary).toBe(true);
  });

  it("parses local_directory with in_place execution mode", () => {
    const parsed = projectResourceSchema.parse({
      id: "res-2",
      projectId: "proj-1",
      kind: "local_directory",
      name: "laptop",
      userId: "u1",
      daemonId: "dmn-1",
      localPath: "/Users/alice/dev/app",
      executionMode: "in_place",
      isPrimary: true,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    });
    expect(parsed.executionMode).toBe("in_place");
    expect(parsed.repoUrl).toBe("");
    expect(parsed.sparsePaths).toEqual([]);
  });
});

describe("ApiClient.projects resource methods", () => {
  it("calls list, create, update, and delete endpoints", async () => {
    const calls: { method: string; url: string; body?: string }[] = [];
    const sample = {
      id: "res-1",
      projectId: "p1",
      kind: "git_repo",
      name: "core",
      repoUrl: "https://github.com/acme/core",
      baseBranch: "main",
      sparsePaths: ["services/api"],
      executionMode: "worktree",
      isPrimary: true,
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    };

    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      calls.push({ method, url, body: init?.body ? String(init.body) : undefined });
      if (method === "GET") {
        return new Response(JSON.stringify([sample]), { status: 200 });
      }
      if (method === "POST") {
        return new Response(JSON.stringify(sample), { status: 201 });
      }
      if (method === "PATCH") {
        return new Response(JSON.stringify({ ...sample, name: "core-v2" }), { status: 200 });
      }
      return new Response(null, { status: 204 });
    });

    const client = new ApiClient({
      baseUrl: "http://localhost:8080/api",
      getToken: () => "tok",
      fetch: mockFetch as unknown as typeof fetch,
    });

    const listed = await client.projects.resources("p1");
    expect(listed).toHaveLength(1);

    const created = await client.projects.createResource("p1", {
      kind: "git_repo",
      name: "core",
      repoUrl: "acme/core",
      sparsePaths: ["services/api"],
      isPrimary: true,
    });
    expect(created.id).toBe("res-1");

    const updated = await client.projects.updateResource("p1", "res-1", { name: "core-v2" });
    expect(updated.name).toBe("core-v2");

    await client.projects.deleteResource("p1", "res-1");

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      "GET http://localhost:8080/api/projects/p1/resources",
      "POST http://localhost:8080/api/projects/p1/resources",
      "PATCH http://localhost:8080/api/projects/p1/resources/res-1",
      "DELETE http://localhost:8080/api/projects/p1/resources/res-1",
    ]);
  });
});

describe("direct agent assignment and PR merge policy", () => {
  it("parses project prMergePolicy and defaults missing values to done", () => {
    const base = {
      id: "p1",
      key: "ENG",
      name: "Engineering",
      color: "#5566ff",
      status: "active",
      taskCounter: 1,
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    };
    expect(projectSchema.parse(base).prMergePolicy).toBe("done");
    expect(projectSchema.parse({ ...base, prMergePolicy: "wake_owner" }).prMergePolicy).toBe("wake_owner");
    expect(projectSchema.parse({ ...base, prMergePolicy: "none" }).prMergePolicy).toBe("none");
  });

  it("parses task assigneeAgentId and closeOnMerge with null defaults", () => {
    const base = {
      id: "t1",
      number: 1,
      identifier: "TSK-1",
      title: "Direct work",
      status: "todo",
      priority: 0,
      projectId: null,
      assigneeId: null,
      estimate: null,
      dueDate: null,
      position: 1000,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
      completedAt: null,
    };
    const fallback = taskSchema.parse(base);
    expect(fallback.assigneeAgentId).toBeNull();
    expect(fallback.closeOnMerge).toBeNull();

    const setTrue = taskSchema.parse({ ...base, assigneeAgentId: "ag-1", closeOnMerge: true });
    expect(setTrue.assigneeAgentId).toBe("ag-1");
    expect(setTrue.closeOnMerge).toBe(true);

    const setFalse = taskSchema.parse({ ...base, assigneeAgentId: null, closeOnMerge: false });
    expect(setFalse.assigneeAgentId).toBeNull();
    expect(setFalse.closeOnMerge).toBe(false);
  });

  it("serializes null clears separately from omitted fields and builds assigneeAgentId query", async () => {
    expect(buildTaskQuery({ assigneeAgentId: "ag-42", noProject: true })).toBe(
      "?noProject=true&assigneeAgentId=ag-42",
    );

    const bodies: Record<string, unknown>[] = [];
    const urls: string[] = [];
    const taskResp = {
      id: "t1",
      number: 1,
      identifier: "TSK-1",
      title: "Direct work",
      status: "todo",
      priority: 0,
      projectId: null,
      assigneeId: null,
      assigneeAgentId: null,
      closeOnMerge: null,
      estimate: null,
      dueDate: null,
      position: 1000,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
      completedAt: null,
    };
    const projectResp = {
      id: "p1",
      key: "ENG",
      name: "Engineering",
      color: "#5566ff",
      status: "active",
      taskCounter: 1,
      prMergePolicy: "wake_owner",
      position: 0,
      createdAt: "2027-01-01T00:00:00Z",
      updatedAt: "2027-01-01T00:00:00Z",
    };

    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      urls.push(`${init?.method ?? "GET"} ${String(input)}`);
      if (init?.body) {
        bodies.push(JSON.parse(String(init.body)));
      }
      if (String(input).includes("/projects/")) {
        return new Response(JSON.stringify(projectResp), { status: 200 });
      }
      if (String(input).includes("/tasks?")) {
        return new Response(JSON.stringify([taskResp]), { status: 200 });
      }
      return new Response(JSON.stringify(taskResp), { status: 200 });
    });

    const client = new ApiClient({
      baseUrl: "http://localhost:8080/api",
      fetch: mockFetch as unknown as typeof fetch,
    });

    await client.tasks.list({ assigneeAgentId: "ag-1" });
    await client.tasks.update("t1", { title: "Keep agent" });
    await client.tasks.update("t1", { assigneeAgentId: null, closeOnMerge: null });
    await client.projects.update("p1", { prMergePolicy: "wake_owner" });

    expect(urls).toEqual([
      "GET http://localhost:8080/api/tasks?assigneeAgentId=ag-1",
      "PATCH http://localhost:8080/api/tasks/t1",
      "PATCH http://localhost:8080/api/tasks/t1",
      "PATCH http://localhost:8080/api/projects/p1",
    ]);
    expect(bodies[0]).toEqual({ title: "Keep agent" });
    expect("assigneeAgentId" in bodies[0]).toBe(false);
    expect("closeOnMerge" in bodies[0]).toBe(false);
    expect(bodies[1]).toEqual({ assigneeAgentId: null, closeOnMerge: null });
    expect(bodies[2]).toEqual({ prMergePolicy: "wake_owner" });
  });
});
