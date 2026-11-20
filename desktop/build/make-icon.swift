// Draws the todown app icon: an electric-orange elephant on black, as a 1024 px PNG.
// Usage: make-icon <output.png>
import AppKit
import CoreGraphics

let S: CGFloat = 1024
let out = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "icon.png"
let rgb = CGColorSpace(name: CGColorSpace.sRGB)!

func color(_ hex: UInt32, _ a: CGFloat = 1) -> CGColor {
    CGColor(colorSpace: rgb, components: [
        CGFloat((hex >> 16) & 0xFF) / 255, CGFloat((hex >> 8) & 0xFF) / 255, CGFloat(hex & 0xFF) / 255, a,
    ])!
}

let electricTop = color(0xFF8A00)
let electricBottom = color(0xFF3D00)
let bgTop = color(0x1C1C1E)
let bgBottom = color(0x050505)

guard let ctx = CGContext(data: nil, width: Int(S), height: Int(S), bitsPerComponent: 8, bytesPerRow: 0,
                          space: rgb, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
else { fatalError("contexte") }

// Work in a top-left origin, y down.
ctx.translateBy(x: 0, y: S)
ctx.scaleBy(x: 1, y: -1)

// MARK: Tile (macOS icon grid: 824 px rounded square)

let tile = CGPath(roundedRect: CGRect(x: 100, y: 100, width: 824, height: 824), cornerWidth: 186, cornerHeight: 186, transform: nil)
ctx.saveGState()
ctx.addPath(tile)
ctx.clip()
ctx.drawLinearGradient(CGGradient(colorsSpace: rgb, colors: [bgTop, bgBottom] as CFArray, locations: [0, 1])!,
                       start: CGPoint(x: 512, y: 100), end: CGPoint(x: 512, y: 924), options: [])

// MARK: Elephant silhouette (facing left), built from overlapping parts

var parts: [CGPath] = []
func stroked(_ p: CGPath, _ w: CGFloat) -> CGPath {
    p.copy(strokingWithWidth: w, lineCap: .round, lineJoin: .round, miterLimit: 10)
}

// Body and head.
parts.append(CGPath(ellipseIn: CGRect(x: 392, y: 392, width: 420, height: 292), transform: nil))
parts.append(CGPath(ellipseIn: CGRect(x: 238, y: 282, width: 300, height: 290), transform: nil))

// Legs.
for x: CGFloat in [432, 526, 642, 732] {
    parts.append(CGPath(roundedRect: CGRect(x: x, y: 590, width: 72, height: 188), cornerWidth: 26, cornerHeight: 26, transform: nil))
}

// Trunk: wide at the head, thinner at the curled tip.
let trunkTop = CGMutablePath()
trunkTop.move(to: CGPoint(x: 300, y: 450))
trunkTop.addCurve(to: CGPoint(x: 262, y: 640), control1: CGPoint(x: 252, y: 510), control2: CGPoint(x: 248, y: 580))
parts.append(stroked(trunkTop, 80))
let trunkTip = CGMutablePath()
trunkTip.move(to: CGPoint(x: 262, y: 640))
trunkTip.addCurve(to: CGPoint(x: 318, y: 728), control1: CGPoint(x: 270, y: 700), control2: CGPoint(x: 290, y: 735))
trunkTip.addCurve(to: CGPoint(x: 338, y: 690), control1: CGPoint(x: 342, y: 722), control2: CGPoint(x: 348, y: 702))
parts.append(stroked(trunkTip, 50))

// Tail and tuft.
let tail = CGMutablePath()
tail.move(to: CGPoint(x: 800, y: 500))
tail.addCurve(to: CGPoint(x: 846, y: 618), control1: CGPoint(x: 838, y: 525), control2: CGPoint(x: 852, y: 575))
parts.append(stroked(tail, 16))
parts.append(CGPath(ellipseIn: CGRect(x: 828, y: 604, width: 36, height: 44), transform: nil))

// Ear: part of the silhouette (it rises above the head), outlined by a cut.
let ear = CGMutablePath()
ear.move(to: CGPoint(x: 436, y: 312))
ear.addCurve(to: CGPoint(x: 598, y: 410), control1: CGPoint(x: 520, y: 286), control2: CGPoint(x: 598, y: 330))
ear.addCurve(to: CGPoint(x: 502, y: 586), control1: CGPoint(x: 598, y: 500), control2: CGPoint(x: 560, y: 586))
ear.addCurve(to: CGPoint(x: 436, y: 312), control1: CGPoint(x: 434, y: 586), control2: CGPoint(x: 404, y: 420))
ear.closeSubpath()
parts.append(ear)

// One layer: solid union -> gradient on top (sourceIn) -> cut ear outline and eye.
// The layer gets a single electric glow.
ctx.saveGState()
ctx.setShadow(offset: .zero, blur: 70, color: color(0xFF5A00, 0.6))
ctx.beginTransparencyLayer(auxiliaryInfo: nil)

ctx.setFillColor(electricBottom)
for p in parts {
    ctx.addPath(p)
    ctx.fillPath()
}
ctx.setBlendMode(.sourceIn)
ctx.drawLinearGradient(CGGradient(colorsSpace: rgb, colors: [electricTop, electricBottom] as CFArray, locations: [0, 1])!,
                       start: CGPoint(x: 512, y: 280), end: CGPoint(x: 512, y: 780), options: [])

ctx.setBlendMode(.destinationOut)
ctx.addPath(ear)
ctx.setStrokeColor(color(0x000000))
ctx.setLineWidth(15)
ctx.strokePath()
ctx.fillEllipse(in: CGRect(x: 334, y: 398, width: 34, height: 34))

ctx.endTransparencyLayer()
ctx.restoreGState()

// Tusk.
let tusk = CGMutablePath()
tusk.move(to: CGPoint(x: 322, y: 548))
tusk.addCurve(to: CGPoint(x: 226, y: 560), control1: CGPoint(x: 296, y: 578), control2: CGPoint(x: 252, y: 584))
ctx.addPath(stroked(tusk, 22))
ctx.setFillColor(color(0xFFF4E8))
ctx.fillPath()

ctx.restoreGState()

guard let img = ctx.makeImage(),
      let png = NSBitmapImageRep(cgImage: img).representation(using: .png, properties: [:])
else { fatalError("rendu") }
try png.write(to: URL(fileURLWithPath: out))
