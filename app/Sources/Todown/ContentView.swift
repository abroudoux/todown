import AppKit
import SwiftUI

// Native macOS look (HIG): unified toolbar, inset list, sheet for choices,
// system typography and SF Symbols. Light appearance, monochrome tint.

struct ContentView: View {
    @Environment(Store.self) private var store

    var body: some View {
        @Bindable var store = store
        Downloads()
            .frame(minWidth: 560, idealWidth: 640, minHeight: 380, idealHeight: 520)
            .toolbar { Toolbar() }
            .navigationTitle("todown")
            .safeAreaInset(edge: .bottom, spacing: 0) { StatusBar() }
            .sheet(isPresented: $store.showAdd, onDismiss: { store.clear() }) {
                AddSheet()
            }
            .sheet(isPresented: $store.showMissing) {
                MissingSheet()
            }
            .dropDestination(for: URL.self) { urls, _ in
                guard let url = urls.first else { return false }
                store.open(url.absoluteString)
                return true
            }
            .alert("todown", isPresented: Binding(get: { store.error != nil && !store.showAdd && !store.showMissing },
                                                  set: { if !$0 { store.error = nil } })) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(store.error ?? "")
            }
            .tint(.primary)
            .preferredColorScheme(.light)
    }
}

// MARK: - Toolbar

private struct Toolbar: ToolbarContent {
    @Environment(Store.self) private var store

    var body: some ToolbarContent {
        ToolbarItem(placement: .primaryAction) {
            Button {
                store.showAdd = true
            } label: {
                Label("Ajouter", systemImage: "plus")
            }
            .keyboardShortcut("n")
            .help("Ajouter un film ou une liste depuis un lien Letterboxd (⌘N)")
        }
        ToolbarItem(placement: .primaryAction) {
            let action = store.status?.allAction ?? ""
            Button {
                action == "resume" ? store.resumeAll() : store.pauseAll()
            } label: {
                if action == "resume" {
                    Label("Tout reprendre", systemImage: "arrow.clockwise")
                } else {
                    Label("Tout mettre en pause", systemImage: "pause.fill")
                }
            }
            .disabled(action.isEmpty)
            .help(action == "resume" ? "Reprendre tous les téléchargements"
                                     : "Mettre en pause tous les téléchargements (les listes ne lancent plus rien)")
        }
        if let n = store.missing?.missing.count, n > 0 {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    store.showMissing = true
                } label: {
                    Label("Non téléchargés", systemImage: "exclamationmark.circle")
                }
                .help("\(n) film(s) de listes n'ont pas pu être téléchargés")
            }
        }
        ToolbarItem(placement: .primaryAction) {
            Button {
                store.openFilms()
            } label: {
                Label("Ouvrir le dossier des films", systemImage: "folder")
            }
            .help("Ouvrir le dossier des films")
        }
    }
}

// MARK: - Add sheet: link first, then the torrent picker

private struct AddSheet: View {
    @Environment(Store.self) private var store

    var body: some View {
        if let film = store.film {
            FilmSheet(film: film)
        } else if let list = store.listPreview {
            ListPreviewStep(list: list)
        } else {
            LinkStep()
        }
    }
}

private struct LinkStep: View {
    @Environment(Store.self) private var store
    @FocusState private var focused: Bool

    var body: some View {
        @Bindable var store = store
        VStack(alignment: .leading, spacing: 14) {
            Text("Ajouter un film ou une liste").font(.headline)

            TextField("https://letterboxd.com/…", text: $store.link)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
                .onSubmit { store.resolve() }
                .disabled(store.resolving)

            Group {
                if let error = store.error {
                    Label(error, systemImage: "exclamationmark.triangle")
                } else {
                    Text("Colle (⌘V) le lien d'un film, d'une liste ou d'une watchlist Letterboxd. Tu peux aussi glisser un lien sur la fenêtre.")
                }
            }
            .font(.callout)
            .foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true)

            HStack {
                Spacer()
                Button("Annuler", role: .cancel) { store.clear() }
                    .keyboardShortcut(.cancelAction)
                Button {
                    store.resolve()
                } label: {
                    if store.resolving {
                        ProgressView().controlSize(.small).frame(width: 80)
                    } else {
                        Text("Rechercher").frame(minWidth: 80)
                    }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(store.link.trimmingCharacters(in: .whitespaces).isEmpty || store.resolving)
            }
        }
        .padding(20)
        .frame(width: 440)
        .onAppear { focused = true }
    }
}

// MARK: - Torrent picker

private struct FilmSheet: View {
    @Environment(Store.self) private var store
    let film: Film
    @State private var selection: Torrent.ID?

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(alignment: .top, spacing: 16) {
                AsyncImage(url: film.cover.flatMap(URL.init(string:))) { img in
                    img.resizable().aspectRatio(contentMode: .fill)
                } placeholder: {
                    Rectangle().fill(.quaternary)
                }
                .frame(width: 72, height: 108)
                .clipShape(RoundedRectangle(cornerRadius: 6))
                .shadow(color: .black.opacity(0.15), radius: 3, y: 1)

                VStack(alignment: .leading, spacing: 4) {
                    Text(film.title).font(.title2.weight(.semibold))
                    Text(String(film.year)).foregroundStyle(.secondary)
                    Text("Choisis une version. Les sous-titres FR et EN seront ajoutés automatiquement.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .padding(.top, 6)
                }
            }

            Table(film.torrents, selection: $selection) {
                TableColumn("Qualité") { Text($0.quality).fontWeight(.medium) }
                    .width(min: 70, ideal: 80)
                TableColumn("Source", value: \.type).width(min: 60, ideal: 70)
                TableColumn("Codec", value: \.codec).width(min: 50, ideal: 55)
                TableColumn("Taille") { Text($0.size).monospacedDigit() }
                    .width(min: 70, ideal: 80)
                TableColumn("Seeds") { Text("\($0.seeds)").monospacedDigit() }
                    .width(min: 45, ideal: 50)
            }
            .tableStyle(.bordered(alternatesRowBackgrounds: true))
            .frame(height: CGFloat(film.torrents.count) * 26 + 32)
            .contextMenu(forSelectionType: Torrent.ID.self) { _ in } primaryAction: { ids in
                if let id = ids.first { download(id) }
            }

            if let error = store.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }

            HStack {
                Spacer()
                Button("Annuler", role: .cancel) { store.clear() }
                    .keyboardShortcut(.cancelAction)
                Button {
                    if let id = selection { download(id) }
                } label: {
                    if store.adding != nil {
                        ProgressView().controlSize(.small).frame(width: 90)
                    } else {
                        Text("Télécharger").frame(minWidth: 90)
                    }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(selection == nil || store.adding != nil)
            }
        }
        .padding(20)
        .frame(width: 520)
        .onAppear {
            selection = (film.torrents.first { $0.quality == "1080p" } ?? film.torrents.last)?.id
        }
    }

    private func download(_ id: Torrent.ID) {
        if let t = film.torrents.first(where: { $0.id == id }) { store.add(t) }
    }
}

// MARK: - Lists

private struct ListPreviewStep: View {
    @Environment(Store.self) private var store
    let list: ListPreview

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: "list.bullet.rectangle")
                    .font(.system(size: 28))
                    .foregroundStyle(.secondary)
                VStack(alignment: .leading, spacing: 3) {
                    Text(list.name).font(.title3.weight(.semibold))
                    Text("\(list.count) films").foregroundStyle(.secondary)
                }
            }

            LabeledContent("Emplacement") {
                HStack(spacing: 8) {
                    Text(Format.home((store.importParent ?? list.parent) + "/" + list.folder))
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                    Button("Modifier…") { store.chooseImportLocation() }
                }
            }
            Text("Tous les films de la liste sont téléchargés d'un coup dans un dossier à son nom, avec les sous-titres FR et EN. Ceux que tu as déjà sont ignorés.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if let error = store.error {
                Label(error, systemImage: "exclamationmark.triangle")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }

            HStack {
                Spacer()
                Button("Annuler", role: .cancel) { store.clear() }
                    .keyboardShortcut(.cancelAction)
                Button {
                    store.importPreviewedList()
                } label: {
                    if store.importing {
                        ProgressView().controlSize(.small).frame(width: 110)
                    } else {
                        Text("Tout télécharger").frame(minWidth: 110)
                    }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(store.importing)
            }
        }
        .padding(20)
        .frame(width: 460)
    }
}

/// Films of imported lists that could not be downloaded.
private struct MissingSheet: View {
    @Environment(Store.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 3) {
                Text("Films non téléchargés").font(.headline)
                Text("Réessaie une liste pour retenter ses films : ceux déjà téléchargés sont ignorés.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
            .padding([.horizontal, .top], 20)
            .padding(.bottom, 12)
            Divider()
            List {
                ForEach(groups, id: \.url) { g in
                    Section {
                        ForEach(g.films) { f in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(f.name)
                                Text(f.reason).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    } header: {
                        HStack {
                            Text(g.list)
                            Spacer()
                            Button("Réessayer la liste") { store.importList(g.url) }
                                .buttonStyle(.borderless)
                                .disabled(store.importing || !(store.missing?.importing.isEmpty ?? true))
                        }
                    }
                }
            }
            .listStyle(.inset(alternatesRowBackgrounds: false))
            Divider()
            HStack {
                Button("Vider") { store.clearMissing() }
                Spacer()
                Button("OK") {
                    store.error = nil
                    store.showMissing = false
                }
                .keyboardShortcut(.defaultAction)
            }
            .padding(16)
        }
        .frame(width: 520, height: 460)
        .onChange(of: store.missing?.missing.isEmpty) { _, empty in
            if empty == true { store.showMissing = false }
        }
    }

    private var groups: [(list: String, url: String, films: [MissingFilm])] {
        var out: [(list: String, url: String, films: [MissingFilm])] = []
        for f in store.missing?.missing ?? [] {
            if let i = out.firstIndex(where: { $0.url == f.url }) {
                out[i].films.append(f)
            } else {
                out.append((f.list, f.url, [f]))
            }
        }
        return out
    }
}

// MARK: - Downloads list

private struct Downloads: View {
    @Environment(Store.self) private var store

    var body: some View {
        if let s = store.status, !s.downloads.isEmpty {
            List(s.downloads) { d in
                DownloadRow(d: d)
            }
            .listStyle(.inset(alternatesRowBackgrounds: false))
        } else if store.status == nil {
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            ContentUnavailableView {
                Label("Aucun téléchargement", systemImage: "arrow.down.circle")
            } description: {
                Text("Clique sur + (⌘N) ou glisse un lien Letterboxd ici : un film, ou une liste à suivre.")
            }
        }
    }
}

struct DownloadRow: View {
    @Environment(Store.self) private var store
    let d: Download
    @State private var confirmDelete = false

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: Format.symbol(d))
                .font(.system(size: 20, weight: .regular))
                .foregroundStyle(d.state == "error" || d.job?.state == "failed" ? .primary : .secondary)
                .frame(width: 28)

            VStack(alignment: .leading, spacing: 5) {
                HStack(alignment: .firstTextBaseline) {
                    Text(d.name)
                        .font(.body.weight(.medium))
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 8)
                    Text(Format.badge(d))
                        .font(.callout.monospacedDigit())
                        .foregroundStyle(.secondary)
                }
                if showsBar {
                    ProgressView(value: min(max(d.progress, 0), 1))
                        .progressViewStyle(.linear)
                        .controlSize(.small)
                        .opacity(d.paused ? 0.45 : 1)
                }
                Text(Format.line(d))
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }

            HStack(spacing: 2) {
                if d.inTransmission && d.progress < 1 {
                    Button {
                        store.toggle(d)
                    } label: {
                        Image(systemName: d.paused ? "play.fill" : "pause.fill")
                    }
                    .help(d.paused ? "Reprendre" : "Mettre en pause")
                }
                if d.job?.state == "done" {
                    Button {
                        store.play(d)
                    } label: {
                        Image(systemName: "play.rectangle")
                    }
                    .help("Lire le film")
                }
                Button {
                    store.reveal(d)
                } label: {
                    Image(systemName: "magnifyingglass")
                }
                .help("Afficher dans le Finder")
            }
            .buttonStyle(.borderless)
            .imageScale(.medium)
        }
        .padding(.vertical, 6)
        .contentShape(Rectangle())
        .onTapGesture(count: 2) { store.play(d) }
        .contextMenu { menu }
        .confirmationDialog("Supprimer « \(d.name) » et ses fichiers téléchargés ?", isPresented: $confirmDelete) {
            Button("Supprimer les fichiers", role: .destructive) { store.delete(d, withData: true) }
            Button("Annuler", role: .cancel) {}
        } message: {
            Text("Le film final (.mkv) dans ~/films n'est pas supprimé.")
        }
    }

    private var showsBar: Bool {
        d.inTransmission && d.progress < 1 && d.state != "error"
    }

    @ViewBuilder private var menu: some View {
        if d.job?.state == "done" {
            Button("Lire") { store.play(d) }
        }
        Button("Afficher dans le Finder") { store.reveal(d) }
        if d.inTransmission {
            if d.progress < 1 {
                Button(d.paused ? "Reprendre" : "Mettre en pause") { store.toggle(d) }
            }
            Divider()
            Button("Retirer de la liste") { store.delete(d, withData: false) }
            Button("Supprimer avec les fichiers…", role: .destructive) { confirmDelete = true }
        } else {
            Divider()
            Button("Retirer de la liste") { store.forget(d) }
        }
    }
}

// MARK: - Status bar

private struct StatusBar: View {
    @Environment(Store.self) private var store

    var body: some View {
        HStack(spacing: 14) {
            if let s = store.status {
                Label(Format.rate(s.down), systemImage: "arrow.down")
                Label(Format.rate(s.up), systemImage: "arrow.up")
                Spacer()
                Text(message(s))
                Circle()
                    .fill(s.transmission ? Color.primary : Color.clear)
                    .overlay(Circle().strokeBorder(Color.primary, lineWidth: 1))
                    .frame(width: 7, height: 7)
                    .help(s.transmission ? "transmission-daemon actif" : "transmission-daemon arrêté")
            } else {
                Spacer()
            }
        }
        .labelStyle(.titleAndIcon)
        .font(.caption.monospacedDigit())
        .foregroundStyle(.secondary)
        .padding(.horizontal, 14)
        .frame(height: 26)
        .background(.bar)
        .overlay(alignment: .top) { Divider() }
    }

    private func message(_ s: Status) -> String {
        if let l = store.missing?.importing, !l.isEmpty { return "import de « \(l) » en cours…" }
        if !s.transmission { return "transmission-daemon arrêté · brew services start transmission-cli" }
        if !s.agent { return "suivi automatique non installé · todown install" }
        return s.watcher ? "suivi en cours" : "suivi automatique actif"
    }
}

// MARK: - Formatting

enum Format {
    static func bytes(_ n: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: n, countStyle: .file)
    }

    static func rate(_ n: Int64) -> String {
        n <= 0 ? "0 Ko/s" : bytes(n) + "/s"
    }

    static func eta(_ s: Int64) -> String {
        guard s > 0 else { return "" }
        let d = s / 86400, h = (s % 86400) / 3600, m = (s % 3600) / 60
        if d > 0 { return "\(d) j \(h) h" }
        if h > 0 { return "\(h) h \(m) min" }
        if m > 0 { return "\(m) min" }
        return "\(s) s"
    }

    /// ~/films/x instead of /Users/me/films/x.
    static func home(_ path: String) -> String {
        let h = FileManager.default.homeDirectoryForCurrentUser.path
        return path.hasPrefix(h) ? "~" + path.dropFirst(h.count) : path
    }

    static func symbol(_ d: Download) -> String {
        if d.state == "error" || d.job?.state == "failed" { return "exclamationmark.circle" }
        if d.job?.state == "done" { return "checkmark.circle.fill" }
        if d.job?.state == "processing" { return "captions.bubble" }
        switch d.state {
        case "paused": return "pause.circle"
        case "seeding", "finished": return "checkmark.circle"
        case "checking", "queued": return "clock"
        default: return "arrow.down.circle"
        }
    }

    static func badge(_ d: Download) -> String {
        if let j = d.job {
            switch j.state {
            case "done": return "Prêt"
            case "failed": return "Échec"
            case "processing": return "Sous-titres…"
            default: break
            }
        }
        switch d.state {
        case "seeding", "finished": return d.job == nil ? "Terminé" : "En attente"
        case "paused": return "En pause"
        case "checking": return "Vérification"
        case "queued": return "En file d'attente"
        case "error": return "Erreur"
        case "removed": return ""
        default: return "\(Int((d.progress * 100).rounded(.down))) %"
        }
    }

    static func line(_ d: Download) -> String {
        if let e = d.error, !e.isEmpty { return e }
        if let j = d.job, j.state == "failed" { return j.error ?? "Échec du post-traitement" }
        if let j = d.job, j.state == "processing" { return "Recherche et synchronisation des sous-titres, création du mkv" }

        var parts: [String] = []
        switch d.state {
        case "downloading":
            parts.append("\(bytes(d.size - d.left)) sur \(bytes(d.size))")
            parts.append("↓ \(rate(d.down))")
            if d.up > 0 { parts.append("↑ \(rate(d.up))") }
            parts.append("\(d.seeders)/\(d.peers) pairs")
            let e = eta(d.eta)
            if !e.isEmpty { parts.append("\(e) restantes") }
        case "seeding", "finished":
            parts.append(bytes(d.size))
            if d.up > 0 { parts.append("↑ \(rate(d.up))") }
            parts.append(String(format: "ratio %.2f", d.ratio))
            if d.job?.state == "done" { parts.append("mkv + sous-titres FR/EN") }
        case "paused":
            parts.append("\(bytes(d.size - d.left)) sur \(bytes(d.size))")
        case "removed":
            parts.append(d.job?.state == "done" ? "mkv + sous-titres FR/EN" : "Retiré de Transmission")
        default:
            parts.append(bytes(d.size))
        }
        return parts.joined(separator: " · ")
    }
}

// MARK: - Settings (⌘,)

struct SettingsView: View {
    @Environment(Store.self) private var store

    var body: some View {
        Form {
            LabeledContent("Dossier des films") {
                HStack(spacing: 8) {
                    Text(Format.home(store.status?.outDir ?? "~/films"))
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Button("Modifier…") { store.chooseFilmsDir() }
                }
            }
            Text("Emplacement par défaut des films et des listes. Tu peux en choisir un autre à chaque import de liste.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .formStyle(.grouped)
        .frame(width: 460)
        .fixedSize(horizontal: false, vertical: true)
        .preferredColorScheme(.light)
    }
}
