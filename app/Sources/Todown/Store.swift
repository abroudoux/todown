import AppKit
import Observation

@MainActor
@Observable
final class Store {
    var link = ""
    var film: Film?
    var resolving = false
    var adding: String?
    var error: String?
    var status: Status?
    var showAdd = false
    var listPreview: ListPreview?
    var importing = false
    var importParent: String? // location picked for the list import; nil = default
    var missing: MissingReport?
    var showMissing = false

    private var resolvedLink = ""
    private var poller: Task<Void, Never>?

    // MARK: Search

    func resolve() {
        let l = link.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !l.isEmpty, !resolving else { return }
        resolving = true
        error = nil
        film = nil
        listPreview = nil
        Task {
            defer { resolving = false }
            do {
                let r = try await Engine.resolve(l)
                film = r.film
                listPreview = r.list
                resolvedLink = l
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func add(_ torrent: Torrent) {
        guard adding == nil else { return }
        adding = torrent.hash
        error = nil
        Task {
            defer { adding = nil }
            do {
                _ = try await Engine.add(link: resolvedLink, hash: torrent.hash)
                showAdd = false
                film = nil
                link = ""
                await refresh()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func clear() {
        showAdd = false
        film = nil
        listPreview = nil
        importParent = nil
        error = nil
        link = ""
    }

    /// Opens the add sheet on a link and searches it right away.
    func open(_ url: String) {
        guard Self.isLetterboxd(url) else {
            error = "Ce n'est pas un lien Letterboxd."
            return
        }
        film = nil
        error = nil
        link = url
        showAdd = true
        resolve()
    }

    static func isLetterboxd(_ s: String) -> Bool {
        guard let host = URL(string: s)?.host?.lowercased() else { return false }
        return host == "letterboxd.com" || host == "www.letterboxd.com" || host == "boxd.it"
    }

    // MARK: Lists (all the logic lives in todown; the app only shows it)

    /// Downloads every film of the list shown in the add sheet.
    func importPreviewedList() {
        guard let l = listPreview else { return }
        importList(l.url, parent: importParent) { [weak self] in self?.clear() }
    }

    func importList(_ url: String, parent: String? = nil, then done: @escaping () -> Void = {}) {
        guard !importing else { return }
        importing = true
        error = nil
        Task {
            defer { importing = false }
            do {
                try await Engine.importList(url, parent: parent)
                done()
                await refreshMissing()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func clearMissing() {
        Task {
            do { try await Engine.clearMissing() } catch { self.error = error.localizedDescription }
            await refreshMissing()
        }
    }

    func refreshMissing() async {
        if let m = try? await Engine.missing(), m != missing {
            missing = m
        }
    }

    /// Lets the user pick where the previewed list goes.
    func chooseImportLocation() {
        guard let l = listPreview, let path = Self.pickFolder(from: importParent ?? l.parent,
                                                              prompt: "Choisir") else { return }
        importParent = path
    }

    /// Changes the default folder of the films.
    func chooseFilmsDir() {
        guard let path = Self.pickFolder(from: status?.outDir, prompt: "Choisir") else { return }
        Task {
            do { try await Engine.setFilmsDir(path) } catch { self.error = error.localizedDescription }
            await refresh()
        }
    }

    private static func pickFolder(from start: String?, prompt: String) -> String? {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.canCreateDirectories = true
        panel.allowsMultipleSelection = false
        panel.prompt = prompt
        if let start { panel.directoryURL = URL(fileURLWithPath: start) }
        return panel.runModal() == .OK ? panel.url?.path : nil
    }

    func open(folder path: String) {
        NSWorkspace.shared.open(URL(fileURLWithPath: path))
    }

    // MARK: Downloads

    func toggle(_ d: Download) {
        act { d.paused ? try await Engine.resume(hash: d.hash) : try await Engine.pause(hash: d.hash) }
    }

    func pauseAll() {
        act { try await Engine.pauseAll() }
    }

    func resumeAll() {
        act { try await Engine.resumeAll() }
    }

    func forget(_ d: Download) {
        act { try await Engine.remove(hash: d.hash) }
    }

    func delete(_ d: Download, withData: Bool) {
        act { try await Engine.delete(hash: d.hash, withData: withData) }
    }

    private func act(_ op: @escaping () async throws -> Void) {
        Task {
            do { try await op() } catch { self.error = error.localizedDescription }
            await refresh()
        }
    }

    /// Opens the finished mkv in Finder, otherwise the downloaded files.
    func reveal(_ d: Download) {
        let fm = FileManager.default
        if let out = d.job?.output, fm.fileExists(atPath: out) {
            NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: out)])
        } else if let p = d.path, fm.fileExists(atPath: p) {
            NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: p)])
        } else {
            openFilms()
        }
    }

    func play(_ d: Download) {
        guard let out = d.job?.output, FileManager.default.fileExists(atPath: out) else { return reveal(d) }
        NSWorkspace.shared.open(URL(fileURLWithPath: out))
    }

    func openFilms() {
        let dir = status?.outDir ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("films").path
        NSWorkspace.shared.open(URL(fileURLWithPath: dir))
    }

    func refresh() async {
        if let s = try? await Engine.status(), s != status {
            status = s
        }
        await refreshMissing()
    }

    /// Polls fast while the app is in front, slowly in the background.
    func startPolling() {
        guard poller == nil else { return }
        poller = Task {
            while !Task.isCancelled {
                await refresh()
                let active = NSApplication.shared.isActive
                try? await Task.sleep(for: .seconds(active ? 2 : 15))
            }
        }
    }
}
