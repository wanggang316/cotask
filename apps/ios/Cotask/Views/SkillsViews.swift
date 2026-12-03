import SwiftUI

/// A text of instructions in Markdown that a handler of a state follows.
struct Skill: Decodable, Hashable, Identifiable {
    let id: String
    /// The user who created it; only an owner, an admin or the creator changes it.
    let createdBy: String?
    let slug: String
    let name: String
    let description: String
    let content: String
    let builtin: Bool
    let updatedAt: String

    enum CodingKeys: String, CodingKey { case id, createdBy, slug, name, description, content, builtin, updatedAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        createdBy = (try? c.decodeIfPresent(String.self, forKey: .createdBy)) ?? nil
        slug = text(.slug)
        name = text(.name)
        description = text(.description)
        content = text(.content)
        builtin = ((try? c.decodeIfPresent(Bool.self, forKey: .builtin)) ?? nil) ?? false
        updatedAt = text(.updatedAt)
    }
}

struct SkillInput: Encodable {
    var name: String
    var description: String
    var content: String
}

extension APIClient {
    func skills() async throws -> [Skill] {
        try await send(.GET, "/skills", as: [Skill].self)
    }

    func createSkill(_ input: SkillInput) async throws -> Skill {
        try await send(.POST, "/skills", body: input, as: Skill.self)
    }

    func updateSkill(id: String, _ input: SkillInput) async throws -> Skill {
        try await send(.PATCH, "/skills/\(id)", body: input, as: Skill.self)
    }

    func deleteSkill(id: String) async throws {
        try await sendNoContent(.DELETE, "/skills/\(id)")
    }
}

extension AppStore {
    /// Whether the user may change a thing that a member created: an owner,
    /// an admin, or its creator.
    func canManage(createdBy: String?) -> Bool {
        if let role = currentTeam?.role, role == .owner || role == .admin { return true }
        guard case .authenticated(let user) = phase else { return false }
        return createdBy == user.id
    }
}

/// The skills of the team. cotask ships six; a person edits them or adds more.
struct SkillsView: View {
    @Environment(AppStore.self) private var app
    @State private var skills: [Skill] = []
    @State private var errorMessage: String?
    @State private var editing: Skill?
    @State private var creating = false

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                Section {
                    Text("A skill says how a handler does the work of a state. A change applies to the next turn.")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 4, leading: GroupedMetrics.inset + GroupedMetrics.padding, bottom: 4, trailing: GroupedMetrics.inset + GroupedMetrics.padding))
                }
                .listRowBackground(Color.clear)
                GroupSection {
                ForEach(skills) { skill in
                    Button {
                        editing = skill
                    } label: {
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(skill.name)
                                    .font(.body)
                                    .foregroundStyle(Theme.textPrimary)
                                if skill.builtin {
                                    Text("built-in")
                                        .font(.caption2)
                                        .foregroundStyle(Theme.textSecondary)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 1)
                                        .overlay(Capsule().strokeBorder(Theme.border))
                                }
                            }
                            if !skill.description.isEmpty {
                                Text(skill.description)
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                                    .lineLimit(2)
                            }
                        }
                    }
                }
                }
            }
            .groupedListStyle()
        }
        .navigationTitle("Skills")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    creating = true
                } label: {
                    Image(systemName: "plus")
                }
                .accessibilityLabel("New skill")
            }
        }
        .sheet(item: $editing) { skill in
            SkillEditor(skill: skill, readOnly: !app.canManage(createdBy: skill.createdBy)) { await load() }
        }
        .sheet(isPresented: $creating) {
            SkillEditor(skill: nil, readOnly: false) { await load() }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        do {
            skills = try await APIClient.shared.skills()
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            errorMessage = message(error)
        }
    }
}

/// Creates a skill, or edits one: its name, its description and its text.
private struct SkillEditor: View {
    let skill: Skill?
    let readOnly: Bool
    let onChange: () async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var description = ""
    @State private var content = ""
    @State private var busy = false
    @State private var confirmingDelete = false
    @State private var errorMessage: String?

    var body: some View {
        ComposerSheet(
            submitIcon: skill == nil ? "arrow.up" : "checkmark",
            submitLabel: skill == nil ? "Create skill" : "Save",
            canSubmit: readOnly ? nil : (!busy && !name.trimmingCharacters(in: .whitespaces).isEmpty),
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: save
        ) {
            ComposerCapsule(text: skill.map { $0.slug.isEmpty ? "Skill" : $0.slug } ?? "New skill") {
                Image(systemName: "book.closed").foregroundStyle(Theme.accent)
            }
        } content: {
            if readOnly {
                ComposerNote(text: "Only its creator, an owner or an admin of the team changes this skill.", icon: "lock")
            }
            if skill?.slug == "owner" {
                ComposerNote(text: "The owner follows this skill in every task. It is not a skill for a state.")
            }
            Group {
                ComposerTitleField(prompt: "Skill name", text: $name)
                ComposerSubtitleField(prompt: "When to use it", text: $description)
                Rectangle().fill(Theme.border).frame(height: 1).padding(.vertical, 2)
                ComposerBodyField(prompt: "Instructions in Markdown…", text: $content, minLines: 14, monospaced: true)
            }
            .disabled(readOnly)
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .padding(.horizontal, -16)
            }
            if let skill, !skill.builtin, !readOnly {
                Button { confirmingDelete = true } label: {
                    PropertyPill("Delete skill", systemImage: "trash", tint: Theme.danger)
                }
                .padding(.top, 12)
            }
        }
        .confirmationDialog("Delete this skill?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) { delete() }
        }
        .onAppear {
            name = skill?.name ?? ""
            description = skill?.description ?? ""
            content = skill?.content ?? ""
        }
    }

    private func save() {
        busy = true
        let input = SkillInput(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description,
            content: content
        )
        _Concurrency.Task {
            defer { busy = false }
            do {
                if let skill {
                    _ = try await APIClient.shared.updateSkill(id: skill.id, input)
                } else {
                    _ = try await APIClient.shared.createSkill(input)
                }
                await onChange()
                dismiss()
            } catch {
                errorMessage = message(error)
            }
        }
    }

    private func delete() {
        guard let skill else { return }
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                try await APIClient.shared.deleteSkill(id: skill.id)
                await onChange()
                dismiss()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}
