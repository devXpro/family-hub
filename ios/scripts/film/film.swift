// The film's verdict (ios/README.md, "The film"): reads a screen recording of the walk (`FilmUITests`) by the walk's log
// and says, step by step, which states the screen went through and which of them a person sees as a piece.
//
//   swiftc -O film.swift -o film && ./film <recording.mp4> <film.log> <out folder> [--print] [--only <step>[,<step>]] [--clean <step>[,<step>]]
//
// Out: `<step>.jpg` (the states side by side, the changed parts framed), `table.md`, and with `--print` both in the
// output: the sheets as base64 between `FILMSHEET BEGIN <name>` and `FILMSHEET END <name>` (cut out by sheets.sh).
//
// How it looks: the recording is read at 30 pictures a second, each shrunk to 300 pixels across, without the status
// bar. A moment is still when the picture equals the one 100 ms before (a spinner, a caret and the scroll indicator do
// not count); a state is a still stretch. So two changes less than 100 ms apart are one change here, and what changes
// while the screen slides is not seen on its own. The states after the tap:
//   whole     the old screen, the move, the new screen;
//   skeleton  the same with one still skeleton of 300 ms or more in between;
//   whole + fade    a screen on show, then one fade of the whole picture into newer data (`Dissolve`);
//   whole + cut     the same without a fade, allowed only where the walk changed the family's data (`changed`, `old`, `away`);
//   PIECES    anything else, with what came when and which answers of the hub had just come.
// `+ passing`: while the screen moved, something showed that is neither the old screen nor the new one (the sheet has the
// picture, marked `moving`; to be looked at by eye: bars that slide in are there too, and another screen that passes by).
// `+ keyboard` after any of them: the keyboard rose on its own beat. Not counted as states: the capsule of an action
// (the app says when it shows), the pressed look of the control under the finger, and a picture the slow runner held for
// a moment in the middle of a move, a number or a mark that changes in its own place on a page that says how things go
// now («Resources», a job), and the lines of the viewer.

import AVFoundation
import CoreText
import Foundation
import ImageIO

// MARK: Pictures

let W = 300 // across; the height follows the recording
let hz = 30.0
let cell = 4 // pixels of a cell's side

struct Picture {
    var y: [UInt8]
    var cb: [UInt8]
    var cr: [UInt8]
}

struct Box: Equatable {
    var x0: Int, y0: Int, x1: Int, y1: Int // cells, inclusive
    var w: Int { x1 - x0 + 1 }
    var h: Int { y1 - y0 + 1 }
    func grown(_ n: Int) -> Box { Box(x0: x0 - n, y0: y0 - n, x1: x1 + n, y1: y1 + n) }
    func meets(_ b: Box) -> Bool { x0 <= b.x1 && b.x0 <= x1 && y0 <= b.y1 && b.y0 <= y1 }
    func holds(_ x: Double, _ y: Double) -> Bool { Double(x0) <= x && x <= Double(x1 + 1) && Double(y0) <= y && y <= Double(y1 + 1) }
    static func + (a: Box, b: Box) -> Box { Box(x0: min(a.x0, b.x0), y0: min(a.y0, b.y0), x1: max(a.x1, b.x1), y1: max(a.y1, b.y1)) }
}

final class Film {
    let url: URL
    var H = 0
    var points = 402.0 // the screen's width in points, from its pixels (@3x)
    var cols = 0, rows = 0, top = 0

    init(_ url: URL) { self.url = url }

    /// Stretches of the recording that could not be decoded (seconds): a step that meets one is not judged.
    private(set) var holes: [(from: Double, to: Double)] = []

    /// Every picture on the 30 Hz clock: the last frame that was on screen then. A damaged place is skipped.
    func read(_ each: (Double, Picture) -> Void) async throws {
        let asset = AVURLAsset(url: url)
        guard let track = try await asset.loadTracks(withMediaType: .video).first else { throw Failure("no video track") }
        let size = try await track.load(.naturalSize)
        H = Int((Double(W) * size.height / size.width).rounded())
        points = size.width / 3
        cols = W / cell
        rows = H / cell
        top = Int((58 / points * Double(W) / Double(cell)).rounded(.up))
        let end = try await asset.load(.duration).seconds
        var tick = 0
        var last: Picture?
        var frames = 0
        var from = 0.0
        while true {
            let reader = try AVAssetReader(asset: asset)
            let out = AVAssetReaderTrackOutput(track: track, outputSettings: [
                kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_420YpCbCr8BiPlanarFullRange])
            out.alwaysCopiesSampleData = false
            if from > 0 { reader.timeRange = CMTimeRange(start: CMTime(seconds: from, preferredTimescale: 600), duration: .positiveInfinity) }
            reader.add(out)
            guard reader.startReading() else { throw reader.error ?? Failure("the recording does not open") }
            var reached = from
            while let sample = out.copyNextSampleBuffer() {
                guard let pixels = CMSampleBufferGetImageBuffer(sample) else { continue }
                let t = CMSampleBufferGetPresentationTimeStamp(sample).seconds
                if let n = holes.indices.last, holes[n].to < 0 { holes[n].to = t }
                frames += 1
                reached = t
                while let held = last, Double(tick) / hz < t - 0.001 {
                    each(Double(tick) / hz, held)
                    tick += 1
                }
                last = shrink(pixels)
            }
            guard reader.status == .failed else { break }
            // Damaged here: go on a little further, as often as it takes.
            print("FILM damaged at \(String(format: "%.1f", reached)) s: \(reader.error?.localizedDescription ?? "?")")
            if holes.last.map({ $0.to >= 0 }) ?? true { holes.append((reached, -1)) }
            from = max(reached, from) + 0.5
            guard from < end else { break }
        }
        if let n = holes.indices.last, holes[n].to < 0 { holes[n].to = end }
        if let last { for i in 0..<15 { each(Double(tick + i) / hz, last) } }
        print("FILM recording: \(Int(size.width))x\(Int(size.height)), \(frames) frames, \(String(format: "%.0f", Double(tick) / hz)) s")
    }

    private func shrink(_ p: CVPixelBuffer) -> Picture {
        CVPixelBufferLockBaseAddress(p, .readOnly)
        defer { CVPixelBufferUnlockBaseAddress(p, .readOnly) }
        func plane(_ i: Int, _ step: Int, _ offset: Int) -> [UInt8] {
            let base = CVPixelBufferGetBaseAddressOfPlane(p, i)!.assumingMemoryBound(to: UInt8.self)
            let stride = CVPixelBufferGetBytesPerRowOfPlane(p, i)
            let w = CVPixelBufferGetWidthOfPlane(p, i), h = CVPixelBufferGetHeightOfPlane(p, i)
            var out = [UInt8](repeating: 0, count: W * H)
            for y in 0..<H {
                let y0 = y * h / H, y1 = max(y0 + 1, (y + 1) * h / H)
                for x in 0..<W {
                    let x0 = x * w / W, x1 = max(x0 + 1, (x + 1) * w / W)
                    var sum = 0
                    for yy in y0..<y1 { for xx in x0..<x1 { sum += Int(base[yy * stride + xx * step + offset]) } }
                    out[y * W + x] = UInt8(sum / ((y1 - y0) * (x1 - x0)))
                }
            }
            return out
        }
        return Picture(y: plane(0, 1, 0), cb: plane(1, 2, 0), cr: plane(1, 2, 1))
    }

    /// The parts that differ, as boxes of cells.
    func changes(_ a: Picture, _ b: Picture, without masks: [Box] = []) -> [Box] {
        var on = [Bool](repeating: false, count: cols * rows)
        a.y.withUnsafeBufferPointer { ay in b.y.withUnsafeBufferPointer { by in
        a.cb.withUnsafeBufferPointer { ab in b.cb.withUnsafeBufferPointer { bb in
        a.cr.withUnsafeBufferPointer { ar in b.cr.withUnsafeBufferPointer { br in
            for r in top..<rows {
                for c in 0..<(cols - 2) { // the scroll indicator lives in the last two
                    var dy = 0, dc = 0
                    for y in (r * cell)..<((r + 1) * cell) {
                        for x in (c * cell)..<((c + 1) * cell) {
                            let i = y * W + x
                            dy += abs(Int(ay[i]) - Int(by[i]))
                            dc += max(abs(Int(ab[i]) - Int(bb[i])), abs(Int(ar[i]) - Int(br[i])))
                        }
                    }
                    if dy > 7 * cell * cell || dc > 6 * cell * cell { on[r * cols + c] = true }
                }
            }
        }}}}}}
        for m in masks {
            for r in max(0, m.y0)...min(rows - 1, max(0, m.y1)) { for c in max(0, m.x0)...min(cols - 1, max(0, m.x1)) { on[r * cols + c] = false } }
        }
        var boxes: [Box] = []
        var stack: [Int] = []
        for start in on.indices where on[start] {
            var box = Box(x0: cols, y0: rows, x1: 0, y1: 0)
            on[start] = false
            stack.append(start)
            while let i = stack.popLast() {
                let r = i / cols, c = i % cols
                box = box + Box(x0: c, y0: r, x1: c, y1: r)
                for rr in max(0, r - 2)...min(rows - 1, r + 2) {
                    for cc in max(0, c - 2)...min(cols - 1, c + 2) where on[rr * cols + cc] {
                        on[rr * cols + cc] = false
                        stack.append(rr * cols + cc)
                    }
                }
            }
            // A caret, a speck.
            if box.w <= 2, box.h <= 6 { continue }
            if box.w <= 3, box.h <= 1 { continue }
            // The rounded corners of a page that slides away.
            let edge = Int(62 / points * Double(W) / Double(cell)), low = rows - Int(56 / points * Double(W) / Double(cell))
            if box.y0 >= low, box.x1 <= edge || box.x0 >= cols - edge { continue }
            // The home indicator, which hides by itself.
            if box.y0 >= rows - Int(22 / points * Double(W) / Double(cell)), box.h <= 4, box.x0 > cols / 4, box.x1 < cols * 3 / 4 { continue }
            if box.x1 <= 0 || box.x0 >= cols - 3 { continue }
            boxes.append(box)
        }
        return boxes
    }

    /// How much of what changed from `a` to `b` is `a` moved up, down or sideways: a sheet or a page still on its way.
    func shifted(_ a: Picture, _ b: Picture, _ boxes: [Box]) -> Double {
        // The textured spots of the changed parts.
        var spots: [(Int, Int)] = []
        for box in boxes {
            for r in box.y0...box.y1 { for c in box.x0...box.x1 {
                let x = c * cell, y = r * cell
                var low: UInt8 = 255, high: UInt8 = 0
                for yy in y..<(y + cell) { for xx in x..<(x + cell) {
                    low = min(low, b.y[yy * W + xx])
                    high = max(high, b.y[yy * W + xx])
                } }
                if high - low > 40 { spots.append((x, y)) }
            } }
        }
        guard spots.count > 12 else { return 0 }
        var best = 0.0
        func score(_ dx: Int, _ dy: Int) {
            var hits = 0, seen = 0
            for (x, y) in spots {
                let xx = x + dx, yy = y + dy
                guard xx >= 0, yy >= top * cell, xx + cell <= W, yy + cell <= H else { continue }
                seen += 1
                var d = 0
                for j in 0..<cell { for i in 0..<cell { d += abs(Int(b.y[(y + j) * W + x + i]) - Int(a.y[(yy + j) * W + xx + i])) } }
                if d < 22 * cell * cell { hits += 1 }
            }
            if seen * 3 > spots.count { best = max(best, Double(hits) / Double(seen)) }
        }
        for d in stride(from: -H / 2, through: H * 3 / 4, by: 1) where d != 0 { score(0, d) }
        for d in -W / 2...W * 3 / 4 where d != 0 { score(d, 0) }
        return best
    }

    /// How much of `p` is made of the two screens of a move: one of them moved up, down or sideways, or both of them through
    /// each other, or the old one dimmed. A screen that only passes by between them is not.
    func explained(_ p: Picture, _ a: Picture, _ b: Picture) -> Double {
        var spots: [(x: Int, y: Int)] = []
        for r in top..<rows { for c in 0..<(cols - 2) {
            let x = c * cell, y = r * cell
            var low: UInt8 = 255, high: UInt8 = 0
            for yy in y..<(y + cell) { for xx in x..<(x + cell) {
                low = min(low, p.y[yy * W + xx])
                high = max(high, p.y[yy * W + xx])
            } }
            if high - low > 30 { spots.append((x, y)) }
        } }
        guard spots.count > 12 else { return isBlank(b) ? 1 : 0 } // an empty moment
        var known = [Bool](repeating: false, count: spots.count)
        for (i, s) in spots.enumerated() {
            var outside = 0
            // The old screen may be dimmed: only where it had something of its own.
            var low = 255, high = 0
            for j in 0..<cell { for k in 0..<cell {
                let v = Int(a.y[(s.y + j) * W + s.x + k])
                low = min(low, v)
                high = max(high, v)
            } }
            let dims = high - low > 20
            for j in 0..<cell { for k in 0..<cell {
                let n = (s.y + j) * W + s.x + k
                let v = Int(p.y[n]), va = Int(a.y[n]), vb = Int(b.y[n])
                if v > max(va, vb) + 14 || v < min(dims ? va * 2 / 5 : va, vb) - 14 { outside += 1 }
            } }
            known[i] = outside <= 2
        }
        for other in [a, b] {
            var best: [Int] = []
            func look(_ dx: Int, _ dy: Int) {
                var hits: [Int] = []
                for (i, s) in spots.enumerated() {
                    let x = s.x + dx, y = s.y + dy
                    guard x >= 0, x + cell <= W, y >= 0, y + cell <= H else { continue }
                    var d = 0
                    for j in 0..<cell { for k in 0..<cell { d += abs(Int(p.y[(s.y + j) * W + s.x + k]) - Int(other.y[(y + j) * W + x + k])) } }
                    if d < 24 * cell * cell { hits.append(i) }
                }
                if hits.count > best.count { best = hits }
            }
            for d in (-H * 3 / 4)...(H * 3 / 4) { look(0, d) }
            for d in -W...W { look(d, 0) }
            for i in best { known[i] = true }
        }
        return Double(known.filter { $0 }.count) / Double(spots.count)
    }

    /// `b` is `a` a few pixels further: the end of a move, where a spring settles.
    func settles(_ a: Picture, _ b: Picture, _ boxes: [Box]) -> Bool {
        var spots = 0, hits = 0
        for box in boxes {
            for r in box.y0...box.y1 { for c in box.x0...box.x1 {
                let x = c * cell, y = r * cell
                guard x >= 4, y >= 4, x + cell + 4 <= W, y + cell + 4 <= H else { continue }
                var low: UInt8 = 255, high: UInt8 = 0
                for yy in y..<(y + cell) { for xx in x..<(x + cell) {
                    low = min(low, b.y[yy * W + xx])
                    high = max(high, b.y[yy * W + xx])
                } }
                guard high - low > 30 else { continue }
                spots += 1
                var best = Int.max
                for dy in -4...4 { for dx in -10...10 where (dx == 0 || dy == 0) && x + dx >= 0 && x + dx + cell <= W {
                    var d = 0
                    for j in 0..<cell { for i in 0..<cell { d += abs(Int(b.y[(y + j) * W + x + i]) - Int(a.y[(y + dy + j) * W + x + dx + i])) } }
                    best = min(best, d)
                } }
                if best < 26 * cell * cell { hits += 1 }
            } }
        }
        return spots > 0 && hits * 100 >= spots * 88
    }

    /// Nearly one colour: the launch screen, an empty page.
    func isBlank(_ p: Picture) -> Bool {
        var counts = [Int](repeating: 0, count: 256)
        let from = top * cell * W
        let to = p.y.count - Int(24 / points * Double(W)) * W // without the home indicator
        for i in from..<to { counts[Int(p.y[i])] += 1 }
        var best = 0
        for n in 0..<252 { best = max(best, counts[n...(n + 4)].reduce(0, +)) }
        return Double(best) > 0.999 * Double(to - from)
    }

    func isMagenta(_ p: Picture) -> Bool {
        let spots = [(H / 2) * W + W / 2, (H / 3) * W + W / 4]
        return spots.allSatisfy { p.cr[$0] > 200 && p.cb[$0] > 190 }
    }
}

struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ d: String) { description = d }
}

// MARK: The log

struct Step {
    var name: String
    var launch: Bool
    /// The app left and came back to the front: the step starts when it is active again.
    var back = false
    /// Opened by the walk's word, not by a finger.
    var cued = false
    var line: Double // ms, wall clock: the walk's own line
    var start: Double // ms: the finger down, or the app's start
    var lift: Double?
    var end: Double = 0
    var touch: (x: Double, y: Double)?
}

struct Log {
    var steps: [Step] = []
    var missed: [String] = []
    var flashes: [Double] = []
    var answers: [(ms: Double, name: String)] = []
    /// Stretches with a skeleton on screen, by the app's own word.
    var skeletons: [(from: Double, to: Double)] = []
    var toasts: [Double] = []
    var keyboards: [Double] = []

    init(_ path: String) throws {
        var open: Step?
        var skeleton: Double?
        func shut(_ steps: inout [Step], _ ms: Double) {
            if var s = open {
                s.end = ms
                steps.append(s)
            }
            open = nil
        }
        let lines = try String(contentsOfFile: path, encoding: .utf8).split(separator: "\n").compactMap { l -> (Double, [String])? in
            let p = l.split(separator: " ").map(String.init)
            return p.count > 1 ? Double(p[0]).map { ($0, Array(p.dropFirst())) } : nil
        }
        for (ms, p) in lines {
            switch p[0] {
            case "step", "launch":
                shut(&steps, ms)
                open = Step(name: p[1], launch: p[0] == "launch", line: ms, start: ms)
            case "return":
                shut(&steps, ms)
                open = Step(name: p[1], launch: false, back: true, line: ms, start: ms)
            case "active": if open?.back == true { open?.start = ms }
            case "cue-step":
                shut(&steps, ms)
                open = Step(name: p[1], launch: false, cued: true, line: ms, start: ms)
            case "cue": if open?.cued == true { open?.start = ms }
            case "still": shut(&steps, ms)
            case "toast": toasts.append(ms)
            case "keyboard": keyboards.append(ms)
            case "skip", "end": shut(&steps, ms)
            case "miss": missed.append(p[1])
            case "app":
                if open?.launch == true { open?.start = ms } else { shut(&steps, ms) }
                if let s = skeleton { skeletons.append((s, ms)) }
                skeleton = nil
            case "touch" where p.count > 2:
                if open?.launch == false, open?.back == false, open?.cued == false, open?.touch == nil, let x = Double(p[1]), let y = Double(p[2]) {
                    open?.touch = (x, y)
                    open?.start = ms
                }
            case "lift": if open?.touch != nil, open?.lift == nil { open?.lift = ms }
            case "sync" where p[1] == "on": flashes.append(ms)
            case "answer": answers.append((ms, p[1]))
            case "placeholder" where p[1] == "show": skeleton = skeleton ?? ms
            case "placeholder" where p[1] == "hide":
                if let s = skeleton { skeletons.append((s, ms)) }
                skeleton = nil
            case "phase" where p.count > 2:
                if p[2] == "skeleton" { skeleton = skeleton ?? ms } else if let s = skeleton {
                    skeletons.append((s, ms))
                    skeleton = nil
                }
            default: break
            }
        }
    }
}

// MARK: The states of a step

struct Look {
    var from: Double // ms after the tap
    var to: Double
    var picture: Picture
    var spinners: [Box] = []
    /// What changed against the state before.
    var changed: [Box] = []
    var came: [String] = []
    var skeleton = false
    var blank = false
    var keyboard = false
    /// Not a state: a moment of a move that shows neither screen of it.
    var passing = false
}

struct Verdict {
    var step: Step
    var word: String
    var looks: [Look]
    var after: [Look] { Array(looks.dropFirst()) }
}

func judge(_ step: Step, _ shots: [(ms: Double, p: Picture)], film: Film, log: Log, left: Picture?) -> Verdict? {
    guard shots.count > 8 else { return nil }
    let gap = 3
    // What moved within the last 100 ms, tick by tick.
    var moved = [[Box]](repeating: [], count: shots.count)
    for i in gap..<shots.count { moved[i] = film.changes(shots[i - gap].p, shots[i].p) }
    // A spinner: a small part that keeps changing in its place for 600 ms and more. Its place is known for the whole step.
    func small(_ b: Box) -> Bool { b.w <= 11 && b.h <= 11 }
    var places: [Box] = []
    for i in stride(from: 0, to: shots.count, by: 5) {
        for b in moved[i] where small(b) && !places.contains(where: { $0.meets(b) }) {
            let near = max(0, i - 20)...min(shots.count - 1, i + 20)
            if near.filter({ j in moved[j].contains { small($0) && $0.meets(b.grown(1)) } }).count >= 20 { places.append(b.grown(3)) }
        }
    }
    let spin = moved.map { boxes in places.filter { p in boxes.contains { small($0) && $0.meets(p) } } }
    func still(_ i: Int) -> Bool { moved[i].allSatisfy { b in small(b) && places.contains { $0.meets(b) } } }

    var looks: [Look] = []
    var i = gap
    while i < shots.count {
        guard still(i) else { i += 1; continue }
        var j = i
        while j + 1 < shots.count, still(j + 1) { j += 1 }
        // The still stretch began `gap` ticks before the first quiet comparison.
        let spinners = spin[i...j].flatMap { $0 }.reduce(into: [Box]()) { all, b in
            if let k = all.firstIndex(where: { $0.meets(b) }) { all[k] = all[k] + b } else { all.append(b) }
        }
        looks.append(Look(from: shots[max(0, i - gap)].ms - step.start, to: shots[j].ms - step.start, picture: shots[j].p,
                          spinners: spinners, blank: film.isBlank(shots[j].p)))
        i = j + 1
    }
    guard var old = looks.first else { return nil }
    // Before the tap: one old screen, the last one seen.
    let firstAfter = looks.firstIndex { $0.from > 0 } ?? looks.count
    if firstAfter > 0 { old = looks[firstAfter - 1] }
    var states = [old]
    for look in looks[firstAfter...] {
        var look = look
        let before = states[states.count - 1]
        // The capsule of an action comes and goes over the tab bar.
        let k = Double(W) / film.points / Double(cell)
        let capsule = Box(x0: 4, y0: film.rows - Int(150 * k), x1: film.cols - 5, y1: film.rows - Int(80 * k))
        let boxes0 = film.changes(before.picture, look.picture, without: before.spinners + look.spinners)
        // The glass of the tab bar settles for a moment after the finger.
        if look.from < 1800, !boxes0.isEmpty, boxes0.allSatisfy({ $0.y0 >= film.rows - Int(96 * k) }) {
            states[states.count - 1].to = look.to
            states[states.count - 1].picture = look.picture
            continue
        }
        let hides = log.toasts.contains { $0 > step.start - 4000 && $0 < step.start + look.to } ? [capsule] : []
        let boxes = film.changes(before.picture, look.picture, without: before.spinners + look.spinners + hides)
        if boxes.isEmpty {
            states[states.count - 1].to = look.to
            states[states.count - 1].spinners += look.spinners
            continue
        }
        look.changed = boxes
        states.append(look)
    }
    // Held for a moment in the middle of a move (the runner drops frames): part of the move.
    var n = 1
    while n + 1 < states.count {
        let short = states[n].to - states[n].from <= 170
        let move = states[n + 1].from - states[n].to
        let boxes = film.changes(states[n].picture, states[n + 1].picture)
        // The glass of the navigation bar's buttons comes to rest last.
        let inBar = boxes.allSatisfy { $0.y1 <= Int(112 * Double(W) / film.points / Double(cell)) }
        let passes = { film.explained(states[n].picture, states[n - 1].picture, states[n + 1].picture) < 0.6 }
        if short, move > 200 || inBar || film.settles(states[n].picture, states[n + 1].picture, boxes)
            || film.shifted(states[n].picture, states[n + 1].picture, boxes) > 0.6, !passes() {
            states.remove(at: n)
            n = max(1, n - 1) // the one before may be held in the same move
        } else { n += 1 }
    }
    // What goes on in its own place.
    if ["resources", "job", "cleaning"].contains(where: step.name.contains) || step.name.hasPrefix("live") {
        let line = 36 * Double(W) / film.points / Double(cell)
        n = 2
        while n < states.count {
            let boxes = film.changes(states[n - 1].picture, states[n].picture, without: states[n - 1].spinners + states[n].spinners)
            guard boxes.allSatisfy({ Double($0.h) <= line }) else { n += 1; continue }
            states[n].from = states[n - 1].from
            states.remove(at: n - 1)
        }
    }
    // The launch: the home screen and the empty launch screen are the old screen.
    if step.launch { while states.count > 2, states[1].blank { states.remove(at: 0) } }
    // Back from the home screen: the old screen is the app's own, as the system brings it back.
    if step.back, states.count > 1 {
        // Known by the picture the app was left with (`left`); the home screen before it may not have stood still at all.
        let own = left.flatMap { left in states.firstIndex { film.changes($0.picture, left).isEmpty } }
        states.removeFirst(own ?? 1)
    }
    // The pressed look of the control under the finger is still the old screen.
    if let t = step.touch {
        let k = Double(W) / film.points / Double(cell)
        while states.count > 2 {
            let boxes = film.changes(states[0].picture, states[1].picture, without: states[0].spinners + states[1].spinners)
            guard let first = boxes.first else { states.remove(at: 1); continue }
            let all = boxes.dropFirst().reduce(first, +)
            guard all.grown(2).holds(t.x * k, t.y * k), Double(all.h) / k <= 120 else { break }
            states[0].to = states[1].to
            states.remove(at: 1)
        }
    }
    for n in states.indices.dropFirst() {
        if states[n].changed.isEmpty || n == 1 {
            states[n].changed = film.changes(states[n - 1].picture, states[n].picture, without: states[n - 1].spinners + states[n].spinners)
        }
        let at = step.start + states[n].from
        states[n].came = log.answers.filter { $0.ms > step.start + states[n - 1].from && $0.ms > at - 400 && $0.ms <= at + 40 }.map(\.name)
        let middle = step.start + (states[n].from + states[n].to) / 2
        // A slow runner shows a picture up to a second after the app has made it.
        let end = step.start + states[n].to
        states[n].skeleton = log.skeletons.contains {
            ($0.from - 40 <= middle && middle <= $0.to + 40)
                || (n + 1 < states.count && (-40...1200).contains(at - $0.from) && (-40...1200).contains(end - $0.to))
        }
        // The keyboard: the lower part changed soon after the app was told it rises.
        states[n].keyboard = log.keyboards.contains { $0 > step.start + states[n - 1].from && $0 - 50 < at && $0 > at - 900 }
            && states[n].changed.contains { $0.w > film.cols * 4 / 5 && $0.y0 > film.rows / 2 && $0.y1 > film.rows * 4 / 5 }
    }
    var after = Array(states.dropFirst())
    // The keyboard on its own beat is said apart.
    var keyboard = false
    while after.count > 1, after.last?.keyboard == true {
        after.removeLast()
        keyboard = true
    }
    /// How long the skeleton was up: as the app says, its first moments may pass while the page slides in.
    func up(_ look: Look) -> Double {
        let middle = step.start + (look.from + look.to) / 2
        let said = log.skeletons.first { $0.from - 40 <= middle && middle <= $0.to + 40 }.map { $0.to - $0.from } ?? 0
        return max(said, look.to - look.from)
    }
    var word: String
    // Nothing for a moment before the skeleton is allowed.
    if after.count == 3, after[1].skeleton, after[0].to - after[0].from <= 200 { after.removeFirst() }
    if after.isEmpty {
        word = "nothing"
    } else if after.count == 1 {
        word = after[0].skeleton ? "skeleton only" : "whole"
    } else if after.count == 2, after[0].skeleton {
        word = up(after[0]) >= 290 ? "skeleton" : "PIECES"
    } else if after.count == 2, !after[0].blank, after[1].from - after[0].to > 130 {
        word = "whole + fade"
    } else if after.count == 2, step.back || ["changed", "old"].contains(where: step.name.contains) {
        word = "whole + cut"
    } else {
        word = "PIECES"
    }
    if keyboard { word += " + keyboard" }
    // What passes by while the screen moves, and is neither the old screen nor the new one.
    var shown = [states[0]]
    for n in states.indices.dropFirst() {
        defer { shown.append(states[n]) }
        // The system's own zoom of the app from the home screen and back.
        if (step.launch || step.back) && n == 1 { continue }
        let from = step.start + states[n - 1].to, to = step.start + states[n].from
        var run: [(ms: Double, part: Double, p: Picture)] = [], longest = run
        for (i, shot) in shots.enumerated() where i % 2 == 0 && shot.ms > from + 20 && shot.ms < to - 20 {
            let part = film.explained(shot.p, states[n - 1].picture, states[n].picture)
            if part < 0.5 { run.append((shot.ms, part, shot.p)) } else { run = [] }
            if run.count > longest.count { longest = run }
        }
        guard longest.count >= 2 else { continue }
        shown.append(Look(from: longest[0].ms - step.start, to: longest[longest.count - 1].ms - step.start + 67, picture: longest[longest.count / 2].p, passing: true))
        if !word.hasSuffix("passing") { word += " + passing" }
    }
    return Verdict(step: step, word: word, looks: shown)
}

// MARK: The sheet

func sheet(_ v: Verdict, film: Film) -> Data? {
    let shown = Array(v.looks.prefix(9))
    let w = 210, h = w * film.H / W, head = 34, line = 30, pad = 8
    let width = pad + shown.count * (w + pad), height = head + h + line + pad
    guard let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                              space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
    else { return nil }
    ctx.setFillColor(CGColor(gray: 0.2, alpha: 1))
    ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
    ctx.interpolationQuality = .high
    func text(_ s: String, _ x: Int, _ y: Int, _ size: CGFloat, _ color: CGColor) {
        let font = CTFontCreateWithName("Helvetica-Bold" as CFString, size, nil)
        let a = NSAttributedString(string: s, attributes: [.init(kCTFontAttributeName as String): font,
                                                           .init(kCTForegroundColorAttributeName as String): color])
        ctx.textPosition = CGPoint(x: x, y: y)
        CTLineDraw(CTLineCreateWithAttributedString(a), ctx)
    }
    let red = CGColor(red: 1, green: 0.35, blue: 0.3, alpha: 1), white = CGColor(gray: 1, alpha: 1)
    text("\(v.step.name): \(v.word)", pad, height - 23, 16, v.word.hasPrefix("PIECES") ? red : white)
    for (n, look) in shown.enumerated() {
        let x = pad + n * (w + pad)
        guard let image = rgb(look.picture, film.H) else { continue }
        let rect = CGRect(x: x, y: line, width: w, height: h)
        ctx.draw(image, in: rect)
        if n > 0 {
            ctx.setStrokeColor(red)
            ctx.setLineWidth(1.5)
            let k = CGFloat(w * cell) / CGFloat(W)
            for b in look.changed {
                ctx.stroke(CGRect(x: CGFloat(x) + CGFloat(b.x0) * k, y: CGFloat(line + h) - CGFloat(b.y1 + 1) * k,
                                  width: CGFloat(b.w) * k, height: CGFloat(b.h) * k))
            }
        }
        let words = n == 0 ? "before" : "+\(Int(look.from)) ms, \(Int(look.to - look.from)) ms\(look.skeleton ? " sk" : "")\(look.passing ? " moving" : "")"
        text(words, x, 10, 13, white)
    }
    guard let image = ctx.makeImage() else { return nil }
    let data = NSMutableData()
    guard let to = CGImageDestinationCreateWithData(data, "public.jpeg" as CFString, 1, nil) else { return nil }
    CGImageDestinationAddImage(to, image, [kCGImageDestinationLossyCompressionQuality: 0.5] as CFDictionary)
    return CGImageDestinationFinalize(to) ? data as Data : nil
}

/// The same states with nothing drawn over them, at the verdict's own size: for a picture to show to people.
func strip(_ v: Verdict, film: Film) -> Data? {
    let shown = Array(v.looks.prefix(8))
    guard let ctx = CGContext(data: nil, width: shown.count * W, height: film.H, bitsPerComponent: 8, bytesPerRow: 0,
                              space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
    else { return nil }
    for (n, look) in shown.enumerated() {
        if let image = rgb(look.picture, film.H) { ctx.draw(image, in: CGRect(x: n * W, y: 0, width: W, height: film.H)) }
    }
    let data = NSMutableData()
    guard let image = ctx.makeImage(), let to = CGImageDestinationCreateWithData(data, "public.jpeg" as CFString, 1, nil) else { return nil }
    CGImageDestinationAddImage(to, image, [kCGImageDestinationLossyCompressionQuality: 0.75] as CFDictionary)
    return CGImageDestinationFinalize(to) ? data as Data : nil
}

func rgb(_ p: Picture, _ H: Int) -> CGImage? {
    var out = [UInt8](repeating: 255, count: W * H * 4)
    for i in 0..<(W * H) {
        let y = Double(p.y[i]), b = Double(p.cb[i]) - 128, r = Double(p.cr[i]) - 128
        out[i * 4] = UInt8(max(0, min(255, y + 1.5748 * r)))
        out[i * 4 + 1] = UInt8(max(0, min(255, y - 0.1873 * b - 0.4681 * r)))
        out[i * 4 + 2] = UInt8(max(0, min(255, y + 1.8556 * b)))
    }
    return CGDataProvider(data: Data(out) as CFData).flatMap {
        CGImage(width: W, height: H, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: W * 4,
                space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.noneSkipLast.rawValue),
                provider: $0, decode: nil, shouldInterpolate: true, intent: .defaultIntent)
    }
}

/// Where a picture's things are, from top to bottom, in points: the lines and the cards, for the bars against the screen
/// they stand for.
func measure(_ p: Picture, film: Film) -> String {
    let k = film.points / Double(W)
    let back = Int(p.y[(film.H / 2) * W + 2])
    var runs: [(y0: Int, y1: Int, x0: Int, x1: Int)] = []
    for y in (film.top * cell)..<film.H {
        var x0 = W, x1 = -1
        for x in 4..<(W - 8) where abs(Int(p.y[y * W + x]) - back) > 9 {
            x0 = min(x0, x)
            x1 = x
        }
        guard x1 >= 0 else { continue }
        if let last = runs.last, last.y1 >= y - 1, abs(last.x0 - x0) < 12 || last.x0 < x0 {
            runs[runs.count - 1] = (last.y0, y, min(last.x0, x0), max(last.x1, x1))
        } else { runs.append((y, y, x0, x1)) }
    }
    return runs.filter { $0.y1 > $0.y0 }.map {
        "y \(Int(Double($0.y0) * k))-\(Int(Double($0.y1 + 1) * k)) x \(Int(Double($0.x0) * k))-\(Int(Double($0.x1 + 1) * k))"
    }.joined(separator: "; ")
}

/// Where on the screen, in words: the thirds of the height, in points.
func place(_ boxes: [Box], film: Film) -> String {
    let k = film.points / Double(W) * Double(cell)
    return boxes.sorted { $0.w * $0.h > $1.w * $1.h }.prefix(3).map {
        "y \(Int(Double($0.y0) * k))-\(Int(Double($0.y1 + 1) * k)) x \(Int(Double($0.x0) * k))-\(Int(Double($0.x1 + 1) * k))"
    }.joined(separator: "; ") + (boxes.count > 3 ? "; +\(boxes.count - 3)" : "")
}

// MARK: Main

setvbuf(stdout, nil, _IOLBF, 0)
var args = Array(CommandLine.arguments.dropFirst())
let prints = args.contains("--print")
var only: Set<String>?
if let i = args.firstIndex(of: "--only"), i + 1 < args.count {
    only = Set(args[i + 1].split(separator: ",").map(String.init))
    args.removeSubrange(i...(i + 1))
}
var clean: Set<String> = []
if let i = args.firstIndex(of: "--clean"), i + 1 < args.count {
    clean = Set(args[i + 1].split(separator: ",").map(String.init))
    args.removeSubrange(i...(i + 1))
}
args.removeAll { $0.hasPrefix("--") }
guard args.count == 3 else {
    print("film <recording.mp4> <film.log> <out folder> [--print] [--only a,b]")
    exit(2)
}
let film = Film(URL(filePath: args[0]))
let log = try Log(args[1])
let out = URL(filePath: args[2])
try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)

// First pass over the flashes only: the recording's clock against the wall clock.
var edges: [Double] = []
var was = false
var steps = log.steps.filter { only?.contains($0.name) ?? true }
var offset: Double?
var waiting: [(Double, Picture)] = [] // before the clock is known nothing is judged
var shots: [(ms: Double, p: Picture)] = []
var verdicts: [Verdict] = []

func take(_ ms: Double, _ p: Picture) {
    while let s = steps.first {
        if ms < s.start - 400 { return }
        if ms <= s.end + 50 {
            shots.append((ms, p))
            return
        }
        if let v = judge(s, shots, film: film, log: log, left: verdicts.last?.looks.last?.picture) { verdicts.append(v) }
        // The next step's "before" is the end of this one.
        shots = steps.count > 1 ? shots.filter { $0.ms >= steps[1].start - 400 } : []
        steps.removeFirst()
    }
}

try await film.read { t, p in
    let on = film.isMagenta(p)
    if on, !was { edges.append(t * 1000) }
    was = on
    if let offset { return take(t * 1000 + offset, p) }
    if edges.count == 3, log.flashes.count >= 3 {
        let each = zip(log.flashes, edges).map { $0 - $1 }.sorted()
        offset = each[1]
        print("FILM clock: the recording started at \(Int(each[1])), spread \(Int(each[2] - each[0])) ms")
    }
}
if let last = steps.first, let v = judge(last, shots, film: film, log: log, left: verdicts.last?.looks.last?.picture) { verdicts.append(v) }
guard let offset else { throw Failure("no flashes: \(edges.count) in the recording, \(log.flashes.count) in the log") }
if edges.count >= 6, log.flashes.count >= 6 {
    print("FILM drift at the end: \(Int(log.flashes[log.flashes.count - 1] - edges[edges.count - 1] - offset)) ms")
}

// What a damaged place touches says nothing.
for n in verdicts.indices {
    let s = verdicts[n].step
    if film.holes.contains(where: { $0.from * 1000 + offset < s.end + 50 && $0.to * 1000 + offset > s.start - 400 }) {
        verdicts[n].word = "NOT JUDGED (damaged recording)"
    }
}
var table = "| step | verdict | states after the tap | what came when |\n|---|---|---|---|\n"
for v in verdicts {
    let times = v.after.map { "+\(Int($0.from))\($0.passing ? "m" : "")\($0.skeleton ? "s" : "")\($0.blank ? "b" : "")\($0.spinners.isEmpty ? "" : "o")" }.joined(separator: ", ")
    let came = !v.word.hasPrefix("PIECES") ? "" : v.after.map { look in
        "+\(Int(look.from)): \(place(look.changed, film: film))\(look.came.isEmpty ? "" : " [\(look.came.joined(separator: " "))]")"
    }.joined(separator: "<br>")
    table += "| \(v.step.name) | \(v.word) | \(times) | \(came) |\n"
    if let n = v.looks.lastIndex(where: \.skeleton), n > 0, n + 1 < v.looks.count {
        print("FILM bars   \(v.step.name): \(measure(v.looks[n].picture, film: film))")
        print("FILM screen \(v.step.name): \(measure(v.looks[n + 1].picture, film: film))")
    }
    var pictures = [(v.step.name, sheet(v, film: film))]
    if clean.contains(v.step.name) { pictures.append(("clean." + v.step.name, strip(v, film: film))) }
    for (name, picture) in pictures {
        guard let jpeg = picture else { continue }
        try jpeg.write(to: out.appending(path: "\(name).jpg"))
        guard prints else { continue }
        print("FILMSHEET BEGIN \(name)")
        let text = jpeg.base64EncodedString()
        var at = text.startIndex
        while at < text.endIndex {
            let to = text.index(at, offsetBy: 4000, limitedBy: text.endIndex) ?? text.endIndex
            print(text[at..<to])
            at = to
        }
        print("FILMSHEET END \(name)")
    }
}
for m in log.missed { table += "| \(m) | NOT REACHED | | |\n" }
try table.write(to: out.appending(path: "table.md"), atomically: true, encoding: .utf8)
print("FILMTABLE BEGIN\n\(table)FILMTABLE END")
let count = Dictionary(grouping: verdicts, by: \.word).mapValues(\.count).sorted { $0.key < $1.key }
print("FILM \(verdicts.count) steps: " + count.map { "\($0.key) \($0.value)" }.joined(separator: ", ") + ", not reached \(log.missed.count)")
