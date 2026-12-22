"""Build platform wheels and optionally standalone boopp release binaries."""

import argparse
import base64
import csv
import hashlib
import io
import os
from pathlib import Path
import re
import shutil
import stat
import struct
import subprocess
import tempfile
import tomllib
import zipfile


ROOT = Path(__file__).resolve().parents[1]
TARGETS = {
    "win_amd64": ("windows", "amd64"),
    "win_arm64": ("windows", "arm64"),
    "macosx_13_0_arm64": ("darwin", "arm64"),
    "macosx_13_0_x86_64": ("darwin", "amd64"),
    "manylinux_2_17_x86_64": ("linux", "amd64"),
    "manylinux_2_17_aarch64": ("linux", "arm64"),
    "musllinux_1_2_x86_64": ("linux", "amd64"),
    "musllinux_1_2_aarch64": ("linux", "arm64"),
}
VERSION_PATTERN = r"(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)"


def build_binary(output: Path, goos: str, goarch: str, version: str) -> None:
    subprocess.run(
        ["go", "build", "-trimpath", "-ldflags", f"-X main.version={version}",
         "-o", str(output), "./cmd/boopp"],
        cwd=ROOT,
        env={**os.environ, "CGO_ENABLED": "0", "GOOS": goos, "GOARCH": goarch},
        check=True,
    )


def check_macos_minimum(data: bytes, platform_tag: str) -> None:
    if len(data) < 32 or data[:4] != b"\xcf\xfa\xed\xfe":
        raise ValueError(f"{platform_tag}: expected a 64-bit little-endian Mach-O header")
    ncmds, command_bytes = struct.unpack_from("<II", data, 16)
    offset = 32
    end = offset + command_bytes
    if end > len(data):
        raise ValueError(f"{platform_tag}: truncated Mach-O load commands")
    for _ in range(ncmds):
        if offset + 8 > end:
            raise ValueError(f"{platform_tag}: truncated Mach-O load command header")
        cmd, cmdsize = struct.unpack_from("<II", data, offset)
        if cmdsize < 8 or offset + cmdsize > end:
            raise ValueError(f"{platform_tag}: invalid Mach-O load command size")
        if cmd == 0x32:  # LC_BUILD_VERSION
            if cmdsize < 24:
                raise ValueError(f"{platform_tag}: truncated Mach-O LC_BUILD_VERSION")
            platform, minos, _, _ = struct.unpack_from("<4I", data, offset + 8)
            actual = (minos >> 16, (minos >> 8) & 0xFF, minos & 0xFF)
            _, major, minor, _ = platform_tag.split("_", 3)
            expected = (int(major), int(minor), 0)
            if platform != 1 or actual != expected:
                raise ValueError(
                    f"{platform_tag}: Mach-O LC_BUILD_VERSION mismatch: "
                    f"expected platform=1 minos={expected}, found platform={platform} minos={actual}"
                )
            print(f"{platform_tag}: verified Mach-O LC_BUILD_VERSION platform=1 minos={major}.{minor}.0")
            return
        offset += cmdsize
    raise ValueError(f"{platform_tag}: missing Mach-O LC_BUILD_VERSION")


def pypi_description(version: str) -> str:
    """README.md as the PyPI long description.

    Repo-relative links (``LICENSE``, ``docs/...``) would resolve against
    pypi.org, so point them at the tagged source on GitHub. Absolute URLs and
    ``#anchors`` are left alone.
    """
    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    base = f"https://github.com/bhuv-z/boopp/blob/v{version}/"
    return re.sub(r"\]\((?!https?://|#)([^)\s]+)\)", lambda m: f"]({base}{m.group(1)})", readme)


def build_wheel(
    dist: Path, binary: Path, version: str, platform: str, metadata: bytes
) -> Path:
    tag = f"py3-none-{platform}"
    info = f"boopp-{version}.dist-info"
    wheel = dist / f"boopp-{version}-{tag}.whl"
    init = "boopp/__init__.py"
    executable = f"boopp/{binary.name}"
    record_path = f"{info}/RECORD"
    license_path = f"{info}/licenses/LICENSE"
    allowed = {
        init,
        executable,
        f"{info}/METADATA",
        f"{info}/WHEEL",
        license_path,
        record_path,
    }
    binary_data = binary.read_bytes()
    if platform.startswith("macosx_"):
        check_macos_minimum(binary_data, platform)
    entries = {
        init: (ROOT / "python" / "src" / init).read_bytes(),
        executable: binary_data,
        f"{info}/METADATA": metadata,
        license_path: (ROOT / "LICENSE").read_bytes(),
        f"{info}/WHEEL": (
            "Wheel-Version: 1.0\nGenerator: build_wheels.py\n"
            f"Root-Is-Purelib: false\nTag: {tag}\n"
        ).encode(),
    }
    record = io.StringIO(newline="")
    writer = csv.writer(record, lineterminator="\n")
    for name, data in entries.items():
        digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).decode()
        writer.writerow((name, f"sha256={digest.rstrip('=')}", len(data)))
    writer.writerow((record_path, "", ""))
    entries[record_path] = record.getvalue().encode()

    with zipfile.ZipFile(wheel, "w") as archive:
        for name, data in entries.items():
            member = zipfile.ZipInfo(name)
            member.create_system = 3  # Unix file mode, even when building on Windows.
            mode = 0o755 if name == executable else 0o644
            member.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(member, data, compress_type=zipfile.ZIP_DEFLATED)
    with zipfile.ZipFile(wheel) as archive:
        if sorted(archive.namelist()) != sorted(allowed):
            raise ValueError(f"{wheel.name} does not match the wheel entry allow-list")
    return wheel


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--version", required=True, help="Release version X.Y.Z")
    parser.add_argument("--target", choices=TARGETS, help="Platform tag (default: all)")
    parser.add_argument("--release-binaries", action="store_true")
    args = parser.parse_args()
    if not re.fullmatch(VERSION_PATTERN, args.version):
        parser.error("--version must be X.Y.Z without leading zeros")

    with (ROOT / "python" / "pyproject.toml").open("rb") as file:
        project = tomllib.load(file)["project"]
    if args.version != project["version"]:
        parser.error(
            f"--version {args.version} does not match the version declared in "
            f"python/pyproject.toml: {project['version']}"
        )
    (author,) = (entry["name"] for entry in project["authors"])
    metadata = (
        f"Metadata-Version: 2.4\nName: {project['name']}\nVersion: {args.version}\n"
        f"Author: {author}\n"
        f"License-Expression: {project['license']}\nLicense-File: LICENSE\n"
        f"Summary: {project['description']}\nRequires-Python: {project['requires-python']}\n"
        "Description-Content-Type: text/markdown\n"
        f"\n{pypi_description(args.version)}"
    ).encode()

    dist = ROOT / "dist"
    dist.mkdir(exist_ok=True)
    outputs = []
    targets = (args.target,) if args.target else TARGETS
    with tempfile.TemporaryDirectory() as work:
        binaries = {}
        for platform in targets:
            goos, goarch = TARGETS[platform]
            pair = (goos, goarch)
            if pair not in binaries:
                suffix = ".exe" if goos == "windows" else ""
                binary = Path(work) / f"{goos}-{goarch}" / f"boopp{suffix}"
                build_binary(binary, goos, goarch, args.version)
                binaries[pair] = binary
                if args.release_binaries:
                    release = dist / f"boopp-bin-{args.version}-{goos}-{goarch}{suffix}"
                    shutil.copyfile(binary, release)
                    release.chmod(0o755)
                    outputs.append(release)
            outputs.append(build_wheel(dist, binaries[pair], args.version, platform, metadata))

    checksums = []
    for output in sorted(outputs):
        with output.open("rb") as file:
            digest = hashlib.file_digest(file, "sha256").hexdigest()
        checksums.append(f"{digest}  {output.name}\n")
    (dist / "checksums").write_text("".join(checksums), encoding="ascii", newline="\n")


if __name__ == "__main__":
    main()
