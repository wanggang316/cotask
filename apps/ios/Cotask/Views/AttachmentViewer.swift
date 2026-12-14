import SwiftUI
import UIKit
import Photos

// MARK: - Sources

/// Where an image comes from: a file of a task, which loads with the session
/// of the person, or an address on the web.
enum ImageSource: Hashable, Identifiable {
    case attachment(id: String, name: String)
    case remote(URL, name: String)

    var id: String {
        switch self {
        case .attachment(let id, _): return "attachment:" + id
        case .remote(let url, _): return url.absoluteString
        }
    }

    var name: String {
        switch self {
        case .attachment(_, let name): return name
        case .remote(let url, let name): return name.isEmpty ? url.lastPathComponent : name
        }
    }

    init(_ file: Attachment) {
        self = .attachment(id: file.id, name: file.name)
    }

    private static let attachmentPath = try! NSRegularExpression(pattern: #"/attachments/([^/?#]+)/content"#)

    /// The source of the address of an image in Markdown. The address of the
    /// content of a file of the task, as the web app writes it, loads with the
    /// session of the person.
    init?(markdownURL: String, name: String) {
        let ns = markdownURL as NSString
        if let m = Self.attachmentPath.firstMatch(in: markdownURL, range: NSRange(location: 0, length: ns.length)) {
            let id = ns.substring(with: m.range(at: 1)).removingPercentEncoding ?? ns.substring(with: m.range(at: 1))
            self = .attachment(id: id, name: name)
            return
        }
        guard let url = URL(string: markdownURL), let scheme = url.scheme?.lowercased(),
              scheme == "https" || scheme == "http" else { return nil }
        self = .remote(url, name: name)
    }
}

// MARK: - Loading

/// Loads images once and keeps them in memory: the full image for the viewer,
/// and a small one for a thumbnail.
@MainActor
final class ImageCache {
    static let shared = ImageCache()

    private let full: NSCache<NSString, UIImage> = {
        let c = NSCache<NSString, UIImage>()
        c.totalCostLimit = 120 << 20
        return c
    }()
    private let small: NSCache<NSString, UIImage> = {
        let c = NSCache<NSString, UIImage>()
        c.totalCostLimit = 40 << 20
        return c
    }()
    private var loading: [String: _Concurrency.Task<UIImage?, Never>] = [:]

    func cached(_ source: ImageSource) -> UIImage? {
        full.object(forKey: source.id as NSString)
    }

    func cachedThumbnail(_ source: ImageSource) -> UIImage? {
        small.object(forKey: source.id as NSString)
    }

    func image(_ source: ImageSource) async -> UIImage? {
        let key = source.id
        if let hit = full.object(forKey: key as NSString) { return hit }
        if let running = loading[key] { return await running.value }
        let task = _Concurrency.Task<UIImage?, Never> {
            guard let data = await Self.data(source) else { return nil }
            return await Self.decode(data)
        }
        loading[key] = task
        let image = await task.value
        loading[key] = nil
        if let image { full.setObject(image, forKey: key as NSString, cost: Self.cost(image)) }
        return image
    }

    /// The image, at most `maxPixels` on its long side.
    func thumbnail(_ source: ImageSource, maxPixels: CGFloat = 720) async -> UIImage? {
        let key = source.id as NSString
        if let hit = small.object(forKey: key) { return hit }
        guard let image = await image(source) else { return nil }
        let longest = max(image.size.width, image.size.height) * image.scale
        var thumb = image
        if longest > maxPixels {
            let ratio = maxPixels / longest
            let size = CGSize(width: image.size.width * image.scale * ratio,
                              height: image.size.height * image.scale * ratio)
            thumb = await image.byPreparingThumbnail(ofSize: size) ?? image
        }
        small.setObject(thumb, forKey: key, cost: Self.cost(thumb))
        return thumb
    }

    private nonisolated static func data(_ source: ImageSource) async -> Data? {
        switch source {
        case .attachment(let id, _):
            return try? await APIClient.shared.attachmentContent(id: id)
        case .remote(let url, _):
            guard let (data, response) = try? await URLSession.shared.data(from: url),
                  (response as? HTTPURLResponse).map({ (200...299).contains($0.statusCode) }) ?? true
            else { return nil }
            return data
        }
    }

    private nonisolated static func decode(_ data: Data) async -> UIImage? {
        guard let image = UIImage(data: data) else { return nil }
        return await image.byPreparingForDisplay() ?? image
    }

    private static func cost(_ image: UIImage) -> Int {
        Int(image.size.width * image.scale * image.size.height * image.scale * 4)
    }
}

// MARK: - Thumbnail

/// An image of a task, small: as it is, up to `maxHeight` high, or a square
/// of `square` points cut to fill.
struct AttachmentThumbnail: View {
    let source: ImageSource
    var maxHeight: CGFloat = 220
    var square: CGFloat?
    var fitsFrameToImage = false

    @State private var image: UIImage?
    @State private var failed = false

    var body: some View {
        content
            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Theme.border))
            .contentShape(Rectangle())
            .task(id: source) {
                if let hit = await ImageCache.shared.cachedThumbnail(source) {
                    image = hit
                    return
                }
                image = await ImageCache.shared.thumbnail(source)
                failed = image == nil
            }
    }

    func preview(_ image: UIImage) -> some View {
        let size = image.size
        let height = min(maxHeight, size.height)
        // A flexible frame can take the full message width even when the height limits the image.
        let width = fitsFrameToImage ? size.width * (height / size.height) : size.width
        return Image(uiImage: image)
            .resizable()
            .aspectRatio(size, contentMode: .fit)
            .frame(maxWidth: width, maxHeight: height)
    }

    @ViewBuilder
    private var content: some View {
        if let image {
            if let square {
                Image(uiImage: image)
                    .resizable()
                    .scaledToFill()
                    .frame(width: square, height: square)
                    .clipped()
            } else {
                preview(image)
            }
        } else {
            ZStack {
                Theme.panel
                if failed {
                    VStack(spacing: 4) {
                        Image(systemName: "photo")
                        if square == nil {
                            Text(source.name).font(.caption2).lineLimit(1)
                        }
                    }
                    .foregroundStyle(Theme.textSecondary)
                    .padding(6)
                } else {
                    ProgressView().tint(Theme.textSecondary)
                }
            }
            .frame(width: square ?? 180, height: square ?? 120)
        }
    }
}

// MARK: - Viewer

/// The images a viewer shows, and the one it opens on.
struct ImageGallery: Identifiable {
    let sources: [ImageSource]
    let start: String
    var id: String { start }

    /// The images of the files, opened on `file`.
    init(files: [Attachment], start file: Attachment) {
        let images = files.filter(\.isImage)
        sources = (images.isEmpty ? [file] : images).map { ImageSource($0) }
        start = ImageSource(file).id
    }
}

/// Images full screen, on black: a pinch or a double tap zooms, a swipe goes
/// to the next one, a swipe down closes. The image can be saved to Photos or
/// shared.
struct ImageViewer: View {
    let sources: [ImageSource]

    @Environment(\.dismiss) private var dismiss
    @State private var selection: String
    @State private var chrome = true
    @State private var dragOffset: CGFloat = 0
    @State private var notice: String?
    @State private var loaded: [String: UIImage] = [:]

    init(sources: [ImageSource], start: String) {
        self.sources = sources
        _selection = State(initialValue: start)
    }

    private var current: ImageSource? { sources.first { $0.id == selection } ?? sources.first }
    private var currentImage: UIImage? { current.flatMap { loaded[$0.id] } }
    private var position: Int { (sources.firstIndex { $0.id == selection } ?? 0) + 1 }

    var body: some View {
        let fade = Double(1 - min(abs(dragOffset) / CGFloat(400), CGFloat(0.7)))
        return ZStack {
            Color.black
                .opacity(fade)
                .ignoresSafeArea()

            TabView(selection: $selection) {
                ForEach(sources) { source in
                    ImagePage(
                        source: source,
                        onLoad: { loaded[source.id] = $0 },
                        onTap: { withAnimation(.easeInOut(duration: 0.2)) { chrome.toggle() } },
                        onDrag: { dragOffset = $0 },
                        onDismiss: { dismiss() }
                    )
                    .tag(source.id)
                }
            }
            .tabViewStyle(.page(indexDisplayMode: .never))
            .ignoresSafeArea()

            if chrome {
                VStack {
                    topBar
                    Spacer()
                    bottomBar
                }
                .transition(.opacity)
                .opacity(dragOffset == 0 ? 1 : 0)
            }

            if let notice {
                Text(notice)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(.white)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .background(.ultraThinMaterial, in: Capsule())
                    .environment(\.colorScheme, .dark)
                    .transition(.opacity)
            }
        }
        .statusBarHidden(!chrome)
        .preferredColorScheme(.dark)
    }

    private var topBar: some View {
        HStack(spacing: 12) {
            Button {
                dismiss()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 16, weight: .semibold))
                    .frame(width: 36, height: 36)
                    .background(.ultraThinMaterial, in: Circle())
            }
            .accessibilityLabel("Close")
            Spacer(minLength: 8)
            VStack(spacing: 2) {
                Text(current?.name ?? "")
                    .font(.subheadline.weight(.medium))
                    .lineLimit(1)
                if sources.count > 1 {
                    Text("\(position) of \(sources.count)")
                        .font(.caption2)
                        .foregroundStyle(.white.opacity(0.7))
                }
            }
            Spacer(minLength: 8)
            Color.clear.frame(width: 36, height: 36)
        }
        .foregroundStyle(.white)
        .padding(.horizontal, 16)
        .padding(.top, 8)
    }

    private var bottomBar: some View {
        HStack(spacing: 28) {
            if let image = currentImage {
                ShareLink(
                    item: Image(uiImage: image),
                    preview: SharePreview(current?.name ?? "Image", image: Image(uiImage: image))
                ) {
                    Image(systemName: "square.and.arrow.up")
                        .frame(width: 44, height: 44)
                }
                .accessibilityLabel("Share")
                Button {
                    save(image)
                } label: {
                    Image(systemName: "square.and.arrow.down")
                        .frame(width: 44, height: 44)
                }
                .accessibilityLabel("Save to Photos")
            }
        }
        .font(.system(size: 18, weight: .medium))
        .foregroundStyle(.white)
        .padding(.horizontal, 20)
        .background(.ultraThinMaterial, in: Capsule())
        .opacity(currentImage == nil ? 0 : 1)
        .padding(.bottom, 12)
    }

    private func save(_ image: UIImage) {
        PHPhotoLibrary.requestAuthorization(for: .addOnly) { status in
            guard status == .authorized || status == .limited else {
                _Concurrency.Task { @MainActor in show("Allow Cotask to add photos in Settings.") }
                return
            }
            PHPhotoLibrary.shared().performChanges {
                PHAssetChangeRequest.creationRequestForAsset(from: image)
            } completionHandler: { ok, _ in
                _Concurrency.Task { @MainActor in show(ok ? "Saved to Photos" : "Could not save the image.") }
            }
        }
    }

    @MainActor
    private func show(_ text: String) {
        withAnimation { notice = text }
        _Concurrency.Task {
            try? await _Concurrency.Task.sleep(for: .seconds(1.8))
            withAnimation { notice = nil }
        }
    }
}

/// One image of the viewer: it loads, then zooms.
private struct ImagePage: View {
    let source: ImageSource
    let onLoad: (UIImage) -> Void
    let onTap: () -> Void
    let onDrag: (CGFloat) -> Void
    let onDismiss: () -> Void

    @State private var image: UIImage?
    @State private var failed = false

    var body: some View {
        ZStack {
            if let image {
                ZoomableImage(image: image, onTap: onTap, onDrag: onDrag, onDismiss: onDismiss)
            } else if failed {
                VStack(spacing: 8) {
                    Image(systemName: "photo").font(.largeTitle)
                    Text("Could not load \(source.name).").font(.footnote)
                }
                .foregroundStyle(.white.opacity(0.7))
            } else {
                ProgressView().tint(.white)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
        .task(id: source) {
            if let hit = await ImageCache.shared.cached(source) {
                image = hit
            } else {
                image = await ImageCache.shared.image(source)
            }
            if let image { onLoad(image) } else { failed = true }
        }
    }
}

/// An image in a scroll view that zooms: pinch, or double tap to zoom in and
/// out. A tap shows or hides the bars; a swipe down, when not zoomed, closes.
private struct ZoomableImage: UIViewRepresentable {
    let image: UIImage
    let onTap: () -> Void
    let onDrag: (CGFloat) -> Void
    let onDismiss: () -> Void

    func makeUIView(context: Context) -> ZoomingScrollView {
        let view = ZoomingScrollView()
        view.setImage(image)
        return view
    }

    func updateUIView(_ view: ZoomingScrollView, context: Context) {
        if view.imageView.image !== image { view.setImage(image) }
        view.onTap = onTap
        view.onDrag = onDrag
        view.onDismiss = onDismiss
    }
}

final class ZoomingScrollView: UIScrollView, UIScrollViewDelegate, UIGestureRecognizerDelegate {
    let imageView = UIImageView()
    var onTap: (() -> Void)?
    var onDrag: ((CGFloat) -> Void)?
    var onDismiss: (() -> Void)?

    private var laidOutSize: CGSize = .zero
    private lazy var dismissPan = UIPanGestureRecognizer(target: self, action: #selector(handleDismissPan(_:)))

    override init(frame: CGRect) {
        super.init(frame: frame)
        delegate = self
        showsVerticalScrollIndicator = false
        showsHorizontalScrollIndicator = false
        contentInsetAdjustmentBehavior = .never
        decelerationRate = .fast
        bouncesZoom = true
        minimumZoomScale = 1
        maximumZoomScale = 5
        backgroundColor = .clear

        imageView.contentMode = .scaleAspectFit
        imageView.isUserInteractionEnabled = true
        imageView.accessibilityIgnoresInvertColors = true
        addSubview(imageView)

        let doubleTap = UITapGestureRecognizer(target: self, action: #selector(handleDoubleTap(_:)))
        doubleTap.numberOfTapsRequired = 2
        addGestureRecognizer(doubleTap)

        let tap = UITapGestureRecognizer(target: self, action: #selector(handleTap))
        tap.require(toFail: doubleTap)
        addGestureRecognizer(tap)

        dismissPan.delegate = self
        addGestureRecognizer(dismissPan)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    func setImage(_ image: UIImage) {
        imageView.image = image
        laidOutSize = .zero
        setNeedsLayout()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard let image = imageView.image, bounds.width > 0, bounds.height > 0 else { return }
        if laidOutSize != bounds.size {
            laidOutSize = bounds.size
            zoomScale = 1
            let ratio = min(bounds.width / max(image.size.width, 1), bounds.height / max(image.size.height, 1))
            let fitted = CGSize(width: image.size.width * ratio, height: image.size.height * ratio)
            imageView.frame = CGRect(origin: .zero, size: fitted)
            contentSize = fitted
            // A small image may zoom to at least twice the screen.
            maximumZoomScale = max(5, 2 / max(ratio, 0.01))
        }
        center()
    }

    private func center() {
        let dx = max(0, (bounds.width - contentSize.width) / 2)
        let dy = max(0, (bounds.height - contentSize.height) / 2)
        contentInset = UIEdgeInsets(top: dy, left: dx, bottom: dy, right: dx)
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

    func scrollViewDidZoom(_ scrollView: UIScrollView) { center() }

    @objc private func handleTap() { onTap?() }

    @objc private func handleDoubleTap(_ gesture: UITapGestureRecognizer) {
        if zoomScale > minimumZoomScale + 0.01 {
            setZoomScale(minimumZoomScale, animated: true)
        } else {
            let point = gesture.location(in: imageView)
            let scale = min(maximumZoomScale, 2.5)
            let size = CGSize(width: bounds.width / scale, height: bounds.height / scale)
            zoom(to: CGRect(x: point.x - size.width / 2, y: point.y - size.height / 2,
                            width: size.width, height: size.height), animated: true)
        }
    }

    // MARK: Swipe down to close

    override func gestureRecognizerShouldBegin(_ gesture: UIGestureRecognizer) -> Bool {
        guard gesture === dismissPan else { return super.gestureRecognizerShouldBegin(gesture) }
        guard zoomScale <= minimumZoomScale + 0.01 else { return false }
        let v = dismissPan.velocity(in: self)
        return v.y > abs(v.x)
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer,
                           shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        gestureRecognizer === dismissPan && other === panGestureRecognizer
    }

    @objc private func handleDismissPan(_ gesture: UIPanGestureRecognizer) {
        let dy = max(0, gesture.translation(in: self).y)
        switch gesture.state {
        case .changed:
            imageView.transform = CGAffineTransform(translationX: 0, y: dy)
                .scaledBy(x: 1 - min(dy / 2000, 0.2), y: 1 - min(dy / 2000, 0.2))
            onDrag?(dy)
        case .ended, .cancelled:
            if gesture.state == .ended, dy > 120 || gesture.velocity(in: self).y > 900 {
                onDismiss?()
            } else {
                UIView.animate(withDuration: 0.25, delay: 0, usingSpringWithDamping: 0.85, initialSpringVelocity: 0) {
                    self.imageView.transform = .identity
                }
                onDrag?(0)
            }
        default:
            break
        }
    }
}

// MARK: - Files

/// A file of a task on the device, for Quick Look.
enum AttachmentFiles {
    /// Downloads the file once, into a folder of the caches of the app.
    static func localURL(for file: Attachment) async throws -> URL {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("attachments", isDirectory: true)
            .appendingPathComponent(file.id, isDirectory: true)
        let name = file.name.isEmpty ? "file" : file.name.replacingOccurrences(of: "/", with: "-")
        let url = dir.appendingPathComponent(name)
        if FileManager.default.fileExists(atPath: url.path) { return url }
        let data = try await APIClient.shared.attachmentContent(id: file.id)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        try data.write(to: url, options: .atomic)
        return url
    }
}

// MARK: - List of files

/// The files of a task: the images as a row of thumbnails, the other files as
/// rows with their size. A tap opens a file; a long press deletes it when
/// `onDelete` is set.
struct AttachmentList: View {
    let files: [Attachment]
    let onOpen: (Attachment) -> Void
    var onDelete: ((Attachment) -> Void)?

    init(files: [Attachment], onOpen: @escaping (Attachment) -> Void, onDelete: ((Attachment) -> Void)? = nil) {
        self.files = files
        self.onOpen = onOpen
        self.onDelete = onDelete
    }

    private var images: [Attachment] { files.filter(\.isImage) }
    private var others: [Attachment] { files.filter { !$0.isImage } }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !images.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(images) { file in
                            Button {
                                onOpen(file)
                            } label: {
                                AttachmentThumbnail(source: ImageSource(file), square: 76)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Image \(file.name)")
                            .contextMenu { menu(file) }
                        }
                    }
                    .padding(.vertical, 1)
                }
            }
            if !others.isEmpty {
                VStack(spacing: 0) {
                    ForEach(others) { file in
                        Button {
                            onOpen(file)
                        } label: {
                            HStack(spacing: 8) {
                                Image(systemName: fileIcon(file.contentType))
                                    .foregroundStyle(Theme.textSecondary)
                                Text(file.name)
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textPrimary)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                Text(ByteFormatting.string(file.size))
                                    .font(.caption2)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .contextMenu { menu(file) }
                        if file.id != others.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
            }
        }
    }

    @ViewBuilder
    private func menu(_ file: Attachment) -> some View {
        Button {
            onOpen(file)
        } label: {
            SwiftUI.Label(file.isImage ? "View" : "Preview", systemImage: file.isImage ? "photo" : "eye")
        }
        if let onDelete {
            Button(role: .destructive) {
                onDelete(file)
            } label: {
                SwiftUI.Label("Delete file", systemImage: "trash")
            }
        }
    }
}
