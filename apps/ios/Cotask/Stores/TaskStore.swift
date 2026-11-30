import Foundation
import SwiftUI
import Observation

/// Holds tasks, projects, labels and the active filter. Every mutation routes
/// through the `APIClient`; on a 401 it sets `sessionExpired` so the auth gate
/// can log the user out.
@MainActor
@Observable
final class TaskStore {
    // Data
    var tasks: [Task] = []
    var projects: [Project] = []
    var labels: [Label] = []

    // Filter state
    var query = TaskQuery()

    // UI state
    var isLoading = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient

    init(api: APIClient = .shared) {
        self.api = api
    }

    func reset() {
        tasks = []
        projects = []
        labels = []
        query = TaskQuery()
        errorMessage = nil
        sessionExpired = false
    }

    /// The currently selected project, if the filter targets one.
    var selectedProject: Project? {
        guard let id = query.projectId else { return nil }
        return projects.first { $0.id == id }
    }

    func projectName(for id: String?) -> String? {
        guard let id else { return nil }
        return projects.first { $0.id == id }?.name
    }

    func project(for id: String?) -> Project? {
        guard let id else { return nil }
        return projects.first { $0.id == id }
    }

    // MARK: - Loading

    /// Loads projects + labels once, then tasks. Called on first appearance.
    func loadInitial() async {
        await withTaskErrorHandling {
            async let projects = self.api.projects(includeArchived: true)
            async let labels = self.api.labels()
            async let tasks = self.api.tasks(filter: self.query)
            self.projects = try await projects
            self.labels = try await labels
            self.tasks = try await tasks
        }
    }

    /// Re-fetches tasks for the current filter (used by pull-to-refresh and
    /// whenever the filter changes).
    func refreshTasks() async {
        await withTaskErrorHandling {
            self.tasks = try await self.api.tasks(filter: self.query)
        }
    }

    func refreshAll() async {
        await withTaskErrorHandling {
            async let projects = self.api.projects(includeArchived: true)
            async let tasks = self.api.tasks(filter: self.query)
            self.projects = try await projects
            self.tasks = try await tasks
        }
    }

    func reloadProjects() async {
        await withTaskErrorHandling {
            self.projects = try await self.api.projects(includeArchived: true)
        }
    }

    // MARK: - Mutations

    func createTask(_ req: TaskCreateRequest) async -> Bool {
        var ok = false
        await withTaskErrorHandling {
            let task = try await self.api.createTask(req)
            self.tasks.insert(task, at: 0)
            ok = true
            // Resync against server-side ordering/filtering.
            await self.refreshTasks()
        }
        return ok
    }

    /// Applies a presence-map PATCH and replaces the task in place.
    @discardableResult
    func updateTask(id: String, fields: [String: AnyEncodable]) async -> Task? {
        var updated: Task?
        await withTaskErrorHandling {
            let task = try await self.api.updateTask(id: id, fields: fields)
            self.replace(task)
            updated = task
        }
        return updated
    }

    func setStatus(_ task: Task, to status: TaskStatus) async {
        await updateTask(id: task.id, fields: ["status": AnyEncodable(status.rawValue)])
    }

    func setPriority(_ task: Task, to priority: Priority) async {
        await updateTask(id: task.id, fields: ["priority": AnyEncodable(priority.rawValue)])
    }

    func toggleDone(_ task: Task) async {
        let next: TaskStatus = task.status == .done ? .todo : .done
        await setStatus(task, to: next)
    }

    func deleteTask(_ task: Task) async -> Bool {
        var ok = false
        await withTaskErrorHandling {
            try await self.api.deleteTask(id: task.id)
            self.tasks.removeAll { $0.id == task.id }
            ok = true
        }
        return ok
    }

    func createProject(_ req: ProjectCreateRequest) async -> Bool {
        var ok = false
        await withTaskErrorHandling {
            let project = try await self.api.createProject(req)
            self.projects.append(project)
            ok = true
        }
        return ok
    }

    func deleteProject(_ project: Project) async -> Bool {
        var ok = false
        await withTaskErrorHandling {
            try await self.api.deleteProject(id: project.id)
            self.projects.removeAll { $0.id == project.id }
            if self.query.projectId == project.id {
                self.query.projectId = nil
            }
            ok = true
            await self.refreshTasks()
        }
        return ok
    }

    // MARK: - Helpers

    /// Shows a task that was read elsewhere, such as in its room, in the list.
    func taskChanged(_ task: Task) {
        replace(task)
    }

    private func replace(_ task: Task) {
        if let idx = tasks.firstIndex(where: { $0.id == task.id }) {
            tasks[idx] = task
        }
    }

    /// Runs an async block, translating thrown `APIError`s into UI state. A 401
    /// flips `sessionExpired` so the gate can react.
    private func withTaskErrorHandling(_ block: () async throws -> Void) async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }
        do {
            try await block()
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
