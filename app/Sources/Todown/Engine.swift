import Foundation

// MARK: - Data returned by `todown json …`

struct Film: Decodable, Equatable {
    let title: String
    let year: Int
    let imdbId: String
    let cover: String?
    let torrents: [Torrent]
    let `default`: String // version chosen by todown (best quality)

    var name: String { year > 0 ? "\(title) (\(year))" : title }
}

struct Torrent: Decodable, Identifiable, Equatable {
    let hash: String
    let quality: String
    let type: String
    let codec: String
    let size: String
    let seeds: Int
    let peers: Int

    var id: String { hash }
}

/// What a pasted link points to (decided by todown).
struct Resolved: Decodable {
    let kind: String // film or list
    let film: Film?
    let list: ListPreview?
}

struct ListPreview: Decodable, Equatable {
    let url: String
    let name: String
    let folder: String // folder named after the list, created in the location
    let parent: String // default location (decided by todown)
    let dir: String
    let count: Int
}

/// Imports of Letterboxd lists, as reported by `todown json missing`.
struct MissingReport: Decodable, Equatable {
    let importing: String // list being imported, "" if none
    let last: ImportReport?
    let missing: [MissingFilm]
}

struct ImportReport: Decodable, Equatable {
    let list: String
    let dir: String
    let started: Int
    let present: Int
    let missing: Int
    let error: String?
}

/// A film of an imported list that could not be downloaded.
struct MissingFilm: Decodable, Equatable, Identifiable {
    let slug: String
    let name: String
    let list: String
    let url: String
    let reason: String

    var id: String { url + "/" + slug }
}

struct Job: Decodable {
    let hash: String
    let name: String
    let state: String
}

/// One row of the downloads list: a Transmission torrent and, when added by
/// todown, its post-processing (subtitles + mkv).
struct Download: Decodable, Identifiable, Equatable {
    let hash: String
    let name: String
    let state: String // downloading, seeding, paused, checking, queued, error, finished, removed
    let progress: Double
    let size: Int64
    let left: Int64
    let down: Int64
    let up: Int64
    let eta: Int64
    let peers: Int
    let seeders: Int
    let ratio: Double
    let error: String?
    let path: String?
    let added: Int64
    let job: JobInfo?

    var id: String { hash }
    var paused: Bool { state == "paused" || state == "finished" }
    var inTransmission: Bool { state != "removed" }
}

struct JobInfo: Decodable, Equatable {
    let state: String // pending, processing, done, failed
    let output: String?
    let error: String?
}

struct Status: Decodable, Equatable {
    let downloads: [Download]
    let down: Int64
    let up: Int64
    let transmission: Bool
    let watcher: Bool
    let agent: Bool
    let outDir: String
    let subtitlesReady: Bool
    let paused: Bool
    let canPauseAll: Bool
    let canResumeAll: Bool
    let allAction: String // pause, resume or ""
}

struct EngineError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

// MARK: - Engine: runs the `todown` CLI, which does the real work.

enum Engine {
    /// Where `todown` may be installed.
    static let executable: URL? = {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let candidates = [
            "\(home)/.local/bin/todown",
            "/opt/homebrew/bin/todown",
            "/usr/local/bin/todown",
            "\(home)/go/bin/todown",
        ]
        return candidates.first { FileManager.default.isExecutableFile(atPath: $0) }
            .map { URL(fileURLWithPath: $0) }
    }()

    /// GUI apps get a minimal PATH; add Homebrew and pipx so todown finds
    /// brew (transmission-daemon), ffmpeg and ffsubsync.
    private static let environment: [String: String] = {
        var env = ProcessInfo.processInfo.environment
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let extra = ["/opt/homebrew/bin", "/usr/local/bin", "\(home)/.local/bin"]
        env["PATH"] = (extra + [env["PATH"] ?? "/usr/bin:/bin:/usr/sbin:/sbin"]).joined(separator: ":")
        return env
    }()

    private static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    private struct ErrorEnvelope: Decodable { let error: String }

    static func resolve(_ link: String) async throws -> Resolved {
        try await call(["resolve", link])
    }

    static func pauseAll() async throws {
        let _: [String: Bool] = try await call(["pause-all"])
    }

    static func resumeAll() async throws {
        let _: [String: Bool] = try await call(["resume-all"])
    }

    static func add(link: String, hash: String) async throws -> Job {
        try await call(["add", link, hash])
    }

    static func status() async throws -> Status {
        try await call(["status"])
    }

    static func remove(hash: String) async throws {
        let _: [String: Bool] = try await call(["remove", hash])
    }

    static func pause(hash: String) async throws {
        let _: [String: Bool] = try await call(["pause", hash])
    }

    static func resume(hash: String) async throws {
        let _: [String: Bool] = try await call(["resume", hash])
    }

    static func delete(hash: String, withData: Bool) async throws {
        let _: [String: Bool] = try await call(["delete", hash] + (withData ? ["data"] : []))
    }

    /// Downloads every film of a list, in the background, into
    /// <parent>/<list name> (nil: todown's default location).
    static func importList(_ url: String, parent: String? = nil) async throws {
        let _: [String: Bool] = try await call(["list-import", url] + (parent.map { [$0] } ?? []))
    }

    /// Changes the default folder of the films.
    static func setFilmsDir(_ path: String) async throws {
        let _: [String: String] = try await call(["films-dir", path])
    }

    static func missing() async throws -> MissingReport {
        try await call(["missing"])
    }

    static func clearMissing() async throws {
        let _: [String: Bool] = try await call(["missing-clear"])
    }

    private static func call<T: Decodable>(_ args: [String]) async throws -> T {
        let data = try await run(["json"] + args)
        if let e = try? decoder.decode(ErrorEnvelope.self, from: data) {
            throw EngineError(message: e.error)
        }
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            let text = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw EngineError(message: text.isEmpty ? "réponse vide de todown" : "réponse illisible: \(text.prefix(200))")
        }
    }

    private static func run(_ args: [String]) async throws -> Data {
        guard let exe = executable else {
            throw EngineError(message: "todown introuvable (installe-le dans ~/.local/bin)")
        }
        return try await withCheckedThrowingContinuation { cont in
            let p = Process()
            p.executableURL = exe
            p.arguments = args
            p.environment = environment
            let out = Pipe()
            p.standardOutput = out
            p.standardError = FileHandle.nullDevice
            p.standardInput = FileHandle.nullDevice

            // Read on a background queue so a large output never blocks the pipe.
            DispatchQueue.global(qos: .userInitiated).async {
                do {
                    try p.run()
                } catch {
                    cont.resume(throwing: error)
                    return
                }
                let data = out.fileHandleForReading.readDataToEndOfFile()
                p.waitUntilExit()
                cont.resume(returning: data)
            }
        }
    }
}
