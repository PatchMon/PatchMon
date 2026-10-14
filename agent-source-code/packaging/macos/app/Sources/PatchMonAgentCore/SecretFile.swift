import Foundation

public struct SecretFile: Sendable {
    public let directory: String
    public let path: String

    public enum Failure: Error, Equatable {
        case mkdtemp(Int32)
        case open(Int32)
        case write(Int32)
    }

    public static func create(contents: String, in parent: String = NSTemporaryDirectory()) throws(Failure) -> SecretFile {
        var template = Array((parent as NSString).appendingPathComponent("patchmon-enrol.XXXXXXXX").utf8CString)
        guard let dirPointer = mkdtemp(&template) else { throw .mkdtemp(errno) }
        let directory = String(cString: dirPointer)
        let path = (directory as NSString).appendingPathComponent("token")
        let fd = open(path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, S_IRUSR | S_IWUSR)
        guard fd >= 0 else {
            let code = errno
            rmdir(directory)
            throw .open(code)
        }
        let bytes = Array((contents + "\n").utf8)
        let written = bytes.withUnsafeBytes { write(fd, $0.baseAddress, $0.count) }
        let writeErrno = errno
        close(fd)
        let file = SecretFile(directory: directory, path: path)
        guard written == bytes.count else {
            file.remove()
            throw .write(writeErrno)
        }
        return file
    }

    public func remove() {
        unlink(path)
        rmdir(directory)
    }
}
