import SwiftUI
import PhotosUI
import UIKit
import UniformTypeIdentifiers

/// A file the person chose to attach to an issue, read into memory.
struct PickedFile: Identifiable, Equatable, Codable {
    private(set) var id = UUID()
    let data: Data
    let name: String
    let contentType: String

    /// The server takes a file of 100 MB at most.
    static let maxSize = 100 << 20

    var size: Int { data.count }

    var formattedSize: String {
        ByteCountFormatter.string(fromByteCount: Int64(size), countStyle: .file)
    }
}

/// Where the person picks files to attach.
enum AttachmentSource: Identifiable {
    case photos, camera, files
    var id: Self { self }

    /// The camera is missing on a simulator and on some iPads.
    static var hasCamera: Bool { UIImagePickerController.isSourceTypeAvailable(.camera) }
}

/// The menu that attaches files: photos and videos of the library, a photo
/// of the camera, or files of the Files app. It hands what the person chose
/// to `onPick`; a file it cannot read, or one over 100 MB, goes to `onError`.
struct AttachmentMenu<MenuLabel: View>: View {
    var disabled = false
    let onPick: ([PickedFile]) -> Void
    let onError: (String) -> Void
    let label: () -> MenuLabel

    @State private var source: AttachmentSource?

    init(
        disabled: Bool = false,
        onPick: @escaping ([PickedFile]) -> Void,
        onError: @escaping (String) -> Void,
        @ViewBuilder label: @escaping () -> MenuLabel
    ) {
        self.disabled = disabled
        self.onPick = onPick
        self.onError = onError
        self.label = label
    }

    var body: some View {
        Menu {
            Button {
                source = .photos
            } label: {
                SwiftUI.Label("Photo library", systemImage: "photo.on.rectangle")
            }
            if AttachmentSource.hasCamera {
                Button {
                    source = .camera
                } label: {
                    SwiftUI.Label("Take photo", systemImage: "camera")
                }
            }
            Button {
                source = .files
            } label: {
                SwiftUI.Label("Choose file", systemImage: "folder")
            }
        } label: {
            label()
        }
        .disabled(disabled)
        .attachmentPickers($source, onPick: onPick, onError: onError)
    }
}

extension View {
    /// Presents the picker of `source` while it is set, and reads what the
    /// person chose into files for `onPick`.
    func attachmentPickers(
        _ source: Binding<AttachmentSource?>,
        onPick: @escaping ([PickedFile]) -> Void,
        onError: @escaping (String) -> Void
    ) -> some View {
        modifier(AttachmentPickers(source: source, onPick: onPick, onError: onError))
    }
}

private struct AttachmentPickers: ViewModifier {
    @Binding var source: AttachmentSource?
    let onPick: ([PickedFile]) -> Void
    let onError: (String) -> Void

    @State private var photoItems: [PhotosPickerItem] = []

    private func showing(_ kind: AttachmentSource) -> Binding<Bool> {
        Binding(
            get: { source == kind },
            set: { if !$0, source == kind { source = nil } }
        )
    }

    func body(content: Content) -> some View {
        content
            .photosPicker(
                isPresented: showing(.photos),
                selection: $photoItems,
                maxSelectionCount: 20,
                selectionBehavior: .ordered,
                matching: .any(of: [.images, .videos])
            )
            .onChange(of: photoItems) { _, items in
                guard !items.isEmpty else { return }
                photoItems = []
                _Concurrency.Task { await readPhotos(items) }
            }
            .fullScreenCover(isPresented: showing(.camera)) {
                CameraPicker { image in
                    source = nil
                    guard let image else { return }
                    guard let data = image.jpegData(compressionQuality: 0.85) else {
                        onError("Could not read the photo.")
                        return
                    }
                    deliver([PickedFile(data: data, name: "photo-\(Self.stamp()).jpg", contentType: "image/jpeg")])
                }
                .ignoresSafeArea()
            }
            .fileImporter(isPresented: showing(.files), allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                switch result {
                case .success(let urls): readFiles(urls)
                case .failure(let error): onError(error.localizedDescription)
                }
            }
    }
    private func readPhotos(_ items: [PhotosPickerItem]) async {
        var files: [PickedFile] = []
        let stamp = Self.stamp()
        for (index, item) in items.enumerated() {
            guard let data = try? await item.loadTransferable(type: Data.self) else {
                onError("Could not read a photo or video.")
                continue
            }
            let type = item.supportedContentTypes.first ?? .jpeg
            let ext = type.preferredFilenameExtension ?? "jpg"
            let kind = type.conforms(to: .movie) ? "video" : "photo"
            let suffix = items.count > 1 ? "-\(index + 1)" : ""
            files.append(PickedFile(
                data: data,
                name: "\(kind)-\(stamp)\(suffix).\(ext)",
                contentType: type.preferredMIMEType ?? "application/octet-stream"
            ))
        }
        deliver(files)
    }

    private func readFiles(_ urls: [URL]) {
        var files: [PickedFile] = []
        for url in urls {
            let access = url.startAccessingSecurityScopedResource()
            defer { if access { url.stopAccessingSecurityScopedResource() } }
            guard let data = try? Data(contentsOf: url) else {
                onError("Could not read \(url.lastPathComponent).")
                continue
            }
            let type = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
            files.append(PickedFile(data: data, name: url.lastPathComponent, contentType: type))
        }
        deliver(files)
    }

    private func deliver(_ files: [PickedFile]) {
        let tooLarge = files.filter { $0.size > PickedFile.maxSize }
        if let first = tooLarge.first {
            onError("\(first.name) is larger than 100 MB, the limit of a file.")
        }
        let accepted = files.filter { $0.size <= PickedFile.maxSize }
        if !accepted.isEmpty { onPick(accepted) }
    }

    private static func stamp() -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyyMMdd-HHmmss"
        return f.string(from: Date())
    }
}

/// The camera of the device, for one photo. It answers nil when the person
/// cancels.
struct CameraPicker: UIViewControllerRepresentable {
    let onFinish: (UIImage?) -> Void

    func makeUIViewController(context: Context) -> UIImagePickerController {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ controller: UIImagePickerController, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator(onFinish: onFinish) }

    final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        let onFinish: (UIImage?) -> Void

        init(onFinish: @escaping (UIImage?) -> Void) { self.onFinish = onFinish }

        func imagePickerController(
            _ picker: UIImagePickerController,
            didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]
        ) {
            onFinish(info[.originalImage] as? UIImage)
        }

        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
            onFinish(nil)
        }
    }
}

/// The files that wait to be uploaded with a new issue, each with a button
/// that removes it.
struct PendingFilesList: View {
    let files: [PickedFile]
    var disabled = false
    let onRemove: (PickedFile) -> Void

    var body: some View {
        FlowLayout(spacing: 6) {
            ForEach(files) { file in
                HStack(spacing: 5) {
                    Image(systemName: fileIcon(file.contentType))
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                    Text(file.name)
                        .font(.caption)
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .frame(maxWidth: 180, alignment: .leading)
                    Text(file.formattedSize)
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                    Button {
                        onRemove(file)
                    } label: {
                        Image(systemName: "xmark")
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(Theme.textSecondary)
                    }
                    .disabled(disabled)
                    .accessibilityLabel("Remove \(file.name)")
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 5)
                .background(Theme.panel)
                .clipShape(Capsule())
                .overlay(Capsule().strokeBorder(Theme.border))
            }
        }
    }
}
