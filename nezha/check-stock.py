"""Read-only OH2P 1.62.41 OTA and Open-XiaoAI file compatibility checks."""
import argparse
import binascii
import hashlib
from pathlib import Path
import struct
import sys

OTA = "7ae2965e997e706ced4e0c347ffcd1797cc82304cdd8a2f94cde215ec2f2b248"
ROOT = "5424d481729a1daba76da702e5ab42029154a176ebebe71a9a97c4647b15df3d"
WHEEL = "a8ea154bf946f985c65fab7d8c08dc73da7ad47a0aebf0d13ae50ae56e369f90"


def require(ok, label):
    if not ok:
        raise SystemExit("MISMATCH: " + label)
    print("MATCH:", label)


def check(folder):
    data = (folder / "mico_all_3c21565bd_1.62.41.bin").read_bytes()
    require(hashlib.sha256(data).hexdigest() == OTA, "OTA SHA-256")
    require((~binascii.crc32(data[12:]) & 0xffffffff) == struct.unpack_from("<I", data, 8)[0], "CRC32")
    segments = {}
    for pos in struct.unpack_from("<8I", data, 16):
        if pos:
            size, name = struct.unpack_from("<I4x32s", data, pos + 8)
            segments[name.rstrip(b"\0")] = data[pos + 48:pos + 48 + size]
    version = segments[b"mico_version"]
    require(b"option HARDWARE 'OH2P'" in version and b"option ROM '1.62.41'" in version, "OH2P 1.62.41")
    root = folder / "stock/root.squashfs"
    require(hashlib.sha256(root.read_bytes()).hexdigest() == ROOT and
            hashlib.sha256(segments[b"root.squashfs"]).hexdigest() == ROOT, "extracted rootfs and OTA segment")
    wheel = folder / "PySquashfsImage-0.9.0-py2.py3-none-any.whl"
    require(hashlib.sha256(wheel.read_bytes()).hexdigest() == WHEEL, "SquashFS reader")
    sys.path.insert(0, str(wheel.resolve()))
    from PySquashfsImage import SquashFsImage
    with SquashFsImage.from_file(str(root)) as image:
        files = {f.path: f for f in image.root.riter()}
        for name in ("/usr/bin/mico_aivs_lab", "/usr/bin/mibrain_service", "/bin/ubus",
                     "/usr/bin/miplayer", "/usr/bin/mphelper", "/usr/sbin/tts_play.sh"):
            require(name in files and files[name].mode & 0o111, name)
        asr = files["/usr/bin/mico_aivs_lab"].read_bytes()
        for marker in (b"instruction.log", b"SpeechRecognizer", b"RecognizeResult", b"is_final"):
            require(marker in asr, "ASR marker " + marker.decode())
        base = Path(__file__).resolve().parent
        client = (base / "dist/oh2p-client").read_bytes()
        require(all(b[:6] == b"\x7fELF\x01\x01" and b[18:20] == b"\x28\x00"
                    for b in (asr, client)), "ELF32 little-endian ARM (not runtime verification)")
        tts = files["/usr/sbin/tts_play.sh"].read_bytes()
        require(tts == (base.parent / "docs/shells/tts_play.sh").read_bytes().replace(b"\r\n", b"\n"),
                "Open-XiaoAI TTS fixture byte equality")
        require(hashlib.sha256(tts).hexdigest() in (base / "native.go").read_text("utf-8"),
                "TTS adapter fingerprint")
    print("STOCK_STATIC_PASS (not device or vendor signature verification)")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("folder", type=Path)
    check(parser.parse_args().folder)
