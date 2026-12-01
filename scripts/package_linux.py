#!/usr/bin/env python3
"""Build Linux DEB and RPM packages from an already compiled executable."""

import argparse
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
NAME = "boltdb-viewer"


def build(binary, output, arch, version, package_format="both"):
    if not re.fullmatch(r"[0-9]+(?:\.[0-9]+){2}", version):
        raise ValueError("version must be numeric major.minor.patch")
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="boltdb-package-") as directory:
        work = Path(directory)
        tree = work / "tree"
        files = {
            binary: "usr/bin/boltdb-viewer",
            ROOT / "packaging/linux/boltdb-viewer.desktop": "usr/share/applications/boltdb-viewer.desktop",
            ROOT / "resources/icon.svg": "usr/share/icons/hicolor/scalable/apps/boltdb-viewer.svg",
            ROOT / "resources/icon.png": "usr/share/icons/hicolor/1024x1024/apps/boltdb-viewer.png",
            ROOT / "README.md": "usr/share/doc/boltdb-viewer/README.md",
            ROOT / "LICENSE": "usr/share/doc/boltdb-viewer/copyright",
        }
        for source, relative in files.items():
            dest = tree / relative
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, dest)
            dest.chmod(0o755 if source == binary else 0o644)

        if package_format in ("both", "rpm"):
            build_rpm(tree, work, output, arch, version)

        if package_format == "rpm":
            return
        control = tree / "DEBIAN/control"
        control.parent.mkdir()
        control.write_text(
            f"Package: {NAME}\nVersion: {version}\nArchitecture: {arch}\n"
            "Maintainer: zc310 <93672020@qq.com>\nSection: utils\nPriority: optional\n"
            "Homepage: https://github.com/zc310/boltdb_viewer\n"
            "Depends: libgtk-3-0, libgl1\n"
            "Description: Browse bbolt databases\n"
            " A desktop viewer for nested bbolt buckets and values.\n",
            encoding="utf-8",
        )
        subprocess.run(
            ["dpkg-deb", "--root-owner-group", "--build", str(tree),
             str(output / f"{NAME}_{version}_linux_{arch}.deb")],
            check=True,
        )


def build_rpm(tree, work, output, arch, version):
    rpm_top = work / "rpm"
    for name in ("BUILD", "BUILDROOT", "RPMS", "SOURCES", "SPECS", "SRPMS"):
        (rpm_top / name).mkdir(parents=True)
    with tarfile.open(rpm_top / "SOURCES/payload.tar.gz", "w:gz") as archive:
        archive.add(tree / "usr", arcname="usr")
    spec = rpm_top / "SPECS/boltdb-viewer.spec"
    spec.write_text(
        f"Name: {NAME}\nVersion: {version}\nRelease: 1\n"
        "Summary: Browse bbolt databases\n"
        "License: Apache-2.0\nURL: https://github.com/zc310/boltdb_viewer\n"
        "Source0: payload.tar.gz\nAutoReqProv: no\nRequires: gtk3, mesa-libGL\n"
        "%description\nA desktop viewer for bbolt databases.\n"
        "%prep\n%setup -q -c\n"
        '%install\nmkdir -p "%{buildroot}"\ncp -a usr "%{buildroot}/"\n'
        "%files\n/usr/bin/boltdb-viewer\n"
        "/usr/share/applications/boltdb-viewer.desktop\n"
        "/usr/share/icons/hicolor/scalable/apps/boltdb-viewer.svg\n"
        "/usr/share/icons/hicolor/1024x1024/apps/boltdb-viewer.png\n"
        "/usr/share/doc/boltdb-viewer\n",
        encoding="utf-8",
    )
    target = {"amd64": "x86_64", "arm64": "aarch64"}[arch]
    subprocess.run(
        ["rpmbuild", "-bb", str(spec), "--target", target,
         "--define", f"_topdir {rpm_top}", "--define", "__os_install_post %{nil}",
         "--define", f"_dbpath {rpm_top / 'db'}",
         "--define", "debug_package %{nil}", "--define", "_build_id_links none",
         "--define", "_binary_payload w9.gzdio"],
        check=True,
    )
    rpms = list((rpm_top / "RPMS").rglob("*.rpm"))
    if len(rpms) != 1:
        raise RuntimeError("expected exactly one RPM")
    shutil.copyfile(rpms[0], output / f"{NAME}_{version}_linux_{arch}.rpm")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--arch", required=True, choices=["amd64", "arm64"])
    parser.add_argument("--version", required=True)
    parser.add_argument("--format", choices=["both", "deb", "rpm"], default="both")
    args = parser.parse_args()
    build(args.binary.resolve(strict=True), args.output.resolve(), args.arch, args.version, args.format)
