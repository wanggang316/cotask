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
    /// The members of the team, for the assignee of a task.
    var users: [User] = []
    /// The states of each project, in order, as they were read last.
    var statesByProject: [String: [ProjectState]] = [:]

    // Filter state
    var query = TaskQuery()

    // UI state
    var isLoading = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient

    private let sleep: (Duration) async throws -> Void

    init(api: APIClient = .shared, sleep: @escaping (Duration) async throws -> Void = {
        try await _Concurrency.Task.sleep(for: $0)
    }) {
        self.sleep = sleep
        self.api = api
    }

    func reset() {
        tasks = []
        projects = []
        labels = []
        users = []
        statesByProject = [:]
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
        users = (try? await api.users()) ?? []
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

    /// A client error ends the stream after one list read. A transient
    /// failure backs off until a successful connection resets the delay.
    func listenProjects() async {
        var retrySeconds = 1
        while !_Concurrency.Task.isCancelled {
            do {
                let streamLogin = api.loginID
                let (bytes, response) = try await api.projectsStream()
                guard !_Concurrency.Task.isCancelled else { return }
                guard let http = response as? HTTPURLResponse else { throw APIError.unknown }
                if (400..<500).contains(http.statusCode) {
                    bytes.task.cancel()
                    await reloadProjects()
                    if http.statusCode == 401 {
                        await api.reportStreamExpiry(loginID: streamLogin)
                        sessionExpired = true
                    }
                    return
                }
                guard http.statusCode == 200 else {
                    bytes.task.cancel()
                    throw APIError.server(http.statusCode, "Projects stream unavailable")
                }
                retrySeconds = 1
                await reloadProjects()
                var event = ""
                for try await line in bytes.lines {
                    if _Concurrency.Task.isCancelled { return }
                    if line.hasPrefix("event:") {
                        event = line.dropFirst("event:".count).trimmingCharacters(in: .whitespaces)
                    } else if line.hasPrefix("data:") {
                        if event == "bot_status" {
                            applyBotStatus(String(line.dropFirst("data:".count)))
                        }
                        event = ""
                    }
                }
            } catch {
                if _Concurrency.Task.isCancelled { return }
                // Without a stream the list is still read.
                if projects.isEmpty { await reloadProjects() }
            }
            do { try await sleep(.seconds(retrySeconds)) } catch { return }
            retrySeconds = min(retrySeconds * 2, 30)
        }
    }

    private struct BotStatusEvent: Decodable {
        let projectId: String
        let botStatus: String?
    }

    /// Applies a `bot_status` event of the projects stream.
    func applyBotStatus(_ json: String) {
        guard let data = json.trimmingCharacters(in: .whitespaces).data(using: .utf8),
              let ev = try? JSONDecoder().decode(BotStatusEvent.self, from: data),
              let i = projects.firstIndex(where: { $0.id == ev.projectId }) else { return }
        let status = (ev.botStatus?.isEmpty ?? true) ? nil : ev.botStatus
        if projects[i].botStatus != status { projects[i].botStatus = status }
    }

    // MARK: - States, people and sub-tasks

    func states(for projectId: String?) -> [ProjectState] {
        guard let projectId else { return [] }
        return statesByProject[projectId] ?? []
    }

    /// Reads the states of a project again.
    func loadStates(projectId: String?) async {
        guard let projectId else { return }
        do {
            let states = try await api.projectStates(projectId: projectId)
            statesByProject[projectId] = states.sorted { $0.position < $1.position }
        } catch APIError.unauthorized {
            if api.loginExpired { sessionExpired = true }
        } catch {
            // Keep the cached states and banner on cancellation or a failed refresh.
            return
        }
    }

    func user(for id: String?) -> User? {
        guard let id else { return nil }
        return users.first { $0.id == id }
    }

    /// The sub-tasks of a task; empty when they cannot be read.
    func subTasks(of id: String) async -> [Task] {
        (try? await api.subTasks(parentId: id)) ?? []
    }

    /// The files of a task, or none when they cannot be read.
    func attachments(of id: String) async -> [Attachment] {
        (try? await api.attachments(taskId: id)) ?? []
    }

    /// The task with this id, from the list or from the server.
    func fetchTask(id: String) async -> Task? {
        if let task = tasks.first(where: { $0.id == id }) { return task }
        return try? await api.task(id: id)
    }

    // MARK: - Mutations

    /// A failed refresh does not undo creation. Only the initiating session can continue to upload.
    func createTask(_ req: TaskCreateRequest, sessionID: UUID) async -> Task? {
        guard api.sessionID == sessionID else { return nil }
        var created: Task?
        await withTaskErrorHandling {
            let task = try await self.api.createTask(req, sessionID: sessionID)
            guard self.api.sessionID == sessionID else { return }
            self.tasks.insert(task, at: 0)
            created = task
            let refreshed = try await self.api.tasks(filter: self.query, sessionID: sessionID)
            guard self.api.sessionID == sessionID else { return }
            self.tasks = refreshed
        }
        return api.sessionID == sessionID ? created : nil
    }

    enum UploadResult: Equatable {
        case uploaded
        case failed(String)
        case cancelled
        case unauthorized
    }

    /// Stop at the first failure. Return its message directly because the
    /// shared banner can belong to a different login after the upload.
    func uploadFiles(
        taskId: String, files: [PickedFile], sessionID: UUID, onUploaded: (PickedFile) -> Void
    ) async -> UploadResult {
        guard api.sessionID == sessionID else { return .cancelled }
        errorMessage = nil
        for file in files {
            do {
                _ = try await api.uploadAttachment(
                    taskId: taskId, data: file.data, name: file.name, contentType: file.contentType, sessionID: sessionID
                )
                guard api.sessionID == sessionID else { return .cancelled }
                onUploaded(file)
            } catch APIError.unauthorized {
                guard api.loginExpired else { return .cancelled }
                sessionExpired = true
                return .unauthorized
            } catch is CancellationError {
                return .cancelled
            } catch {
                guard api.sessionID == sessionID else { return .cancelled }
                let message = (error as? APIError)?.errorDescription ?? error.localizedDescription
                return .failed("\(file.name) failed to upload: \(message)")
            }
        }
        return .uploaded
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

    /// Moves a task to a state of its project.
    func setState(_ task: Task, to state: ProjectState) async {
        await updateTask(id: task.id, fields: ["stateId": AnyEncodable(state.id)])
    }

    /// Assigns the task to a member; nil removes the assignee.
    func setAssignee(_ task: Task, to userId: String?) async {
        await updateTask(id: task.id, fields: ["assigneeId": AnyEncodable(userId)])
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

    /// Changes the given fields of a project, such as its name, color or icon.
    func updateProject(_ project: Project, fields: [String: AnyEncodable]) async -> Bool {
        var ok = false
        await withTaskErrorHandling {
            let updated = try await self.api.updateProject(id: project.id, fields: fields)
            if let i = self.projects.firstIndex(where: { $0.id == updated.id }) {
                self.projects[i] = updated
            }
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
            if api.loginExpired { sessionExpired = true }
        } catch is CancellationError {
            return
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
