import CoreGraphics
import Foundation

let args = CommandLine.arguments
guard args.count == 3 else {
    FileHandle.standardError.write(Data("usage: make-logo-assets.swift <logo_square_default.svg> <Resources dir>\n".utf8))
    exit(2)
}
let svg = try String(contentsOfFile: args[1], encoding: .utf8)
let outDir = URL(fileURLWithPath: args[2])

func firstMatch(_ pattern: String, in text: String) -> [String]? {
    let regex = try! NSRegularExpression(pattern: pattern, options: [.dotMatchesLineSeparators])
    guard let m = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)) else { return nil }
    return (0..<m.numberOfRanges).map { String(text[Range(m.range(at: $0), in: text)!]) }
}

func parsePath(_ d: String, dx: CGFloat = 0, dy: CGFloat = 0) -> CGPath {
    let path = CGMutablePath()
    var tokens = d.split(separator: " ").map(String.init)[...]
    func point() -> CGPoint {
        let x = CGFloat(Double(tokens.removeFirst())!)
        let y = CGFloat(Double(tokens.removeFirst())!)
        return CGPoint(x: x + dx, y: y + dy)
    }
    while let command = tokens.popFirst() {
        switch command {
        case "M": path.move(to: point())
        case "L": path.addLine(to: point())
        case "C":
            let c1 = point(), c2 = point(), end = point()
            path.addCurve(to: end, control1: c1, control2: c2)
        case "Z": path.closeSubpath()
        default: fatalError("unsupported path command \(command)")
        }
    }
    return path
}

guard let bodyD = firstMatch(##"<path fill="#61b33a" d="([^"]+)""##, in: svg)?[1],
      let eye = firstMatch(#"matrix\(1, 0, 0, 1, ([\d.]+), ([\d.]+)\).*?translate\(([\d.]+), ([\d.]+)\).*?<path d="([^"]+)""#, in: svg)
else { fatalError("logo structure not recognised") }

let body = parsePath(bodyD)
let eyePath = parsePath(
    eye[5],
    dx: CGFloat(Double(eye[1])! + Double(eye[3])!),
    dy: CGFloat(Double(eye[2])! + Double(eye[4])!)
)
let bounds = body.boundingBoxOfPath.insetBy(dx: -2, dy: -2)

func writePDF(_ name: String, draw: (CGContext) -> Void) {
    var box = CGRect(origin: .zero, size: bounds.size)
    let url = outDir.appendingPathComponent(name)
    guard let ctx = CGContext(url as CFURL, mediaBox: &box, nil) else { fatalError("cannot write \(name)") }
    ctx.beginPDFPage(nil)
    ctx.translateBy(x: 0, y: bounds.height)
    ctx.scaleBy(x: 1, y: -1)
    ctx.translateBy(x: -bounds.minX, y: -bounds.minY)
    draw(ctx)
    ctx.endPDFPage()
    ctx.closePDF()
    print(url.path)
}

writePDF("MenuBarLogo.pdf") { ctx in
    ctx.addPath(body)
    ctx.addPath(eyePath)
    ctx.setFillColor(CGColor(gray: 0, alpha: 1))
    ctx.fillPath(using: .evenOdd)
}

writePDF("AppLogo.pdf") { ctx in
    ctx.addPath(body)
    ctx.setFillColor(CGColor(srgbRed: 0x61 / 255, green: 0xB3 / 255, blue: 0x3A / 255, alpha: 1))
    ctx.fillPath()
    ctx.addPath(eyePath)
    ctx.setFillColor(CGColor(srgbRed: 0xFF / 255, green: 0x75 / 255, blue: 0x1F / 255, alpha: 1))
    ctx.fillPath()
}
