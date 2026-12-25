import AppKit

let logoPath = CommandLine.arguments[1]
let output = CommandLine.arguments[2]
guard let logo = NSImage(contentsOfFile: logoPath) else { exit(1) }

let size: CGFloat = 1024
let image = NSImage(size: NSSize(width: size, height: size), flipped: false) { rect in
    let tileRect = rect.insetBy(dx: 100, dy: 100)
    let tile = NSBezierPath(roundedRect: tileRect, xRadius: 185, yRadius: 185)
    NSGraphicsContext.saveGraphicsState()
    let shadow = NSShadow()
    shadow.shadowColor = NSColor(white: 0, alpha: 0.28)
    shadow.shadowOffset = NSSize(width: 0, height: -12)
    shadow.shadowBlurRadius = 28
    shadow.set()
    NSColor.white.setFill()
    tile.fill()
    NSGraphicsContext.restoreGraphicsState()
    NSGradient(
        starting: NSColor(srgbRed: 1, green: 1, blue: 1, alpha: 1),
        ending: NSColor(srgbRed: 0.93, green: 0.94, blue: 0.95, alpha: 1)
    )?.draw(in: tile, angle: -90)

    let height = tileRect.height * 0.66
    let width = height * logo.size.width / logo.size.height
    logo.draw(in: NSRect(
        x: tileRect.midX - width / 2 + tileRect.width * 0.04,
        y: tileRect.midY - height / 2,
        width: width,
        height: height
    ))
    return true
}

guard let tiff = image.tiffRepresentation,
      let rep = NSBitmapImageRep(data: tiff),
      let png = rep.representation(using: .png, properties: [:])
else { exit(1) }
try png.write(to: URL(fileURLWithPath: output))
