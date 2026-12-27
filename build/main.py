# main.py
import argparse
import os
import sys

from app.android import AndroidBuilder
from app.apple_go import AppleGoBuilder
from app.apple_gomobile import AppleGoMobileBuilder
from app.linux import LinuxBuilder
from app.windows import WindowsBuilder

LOCAL_ARG = "local"
NO_SNAPSHOT_ARG = "--no-snapshot"


def build_dir_path():
    file_dir = os.path.dirname(__file__)
    dir_path = os.path.abspath(file_dir)
    return dir_path


def parse_build_args(args: list[str]) -> tuple[bool, bool]:
    if len(args) != len(set(args)) or any(
        arg not in (LOCAL_ARG, NO_SNAPSHOT_ARG) for arg in args
    ):
        raise ValueError(f"unsupported args: {args}")
    return LOCAL_ARG in args, NO_SNAPSHOT_ARG not in args


def main(args: list[str]) -> None:
    parser = argparse.ArgumentParser(
        description="Build libXray native artifacts.",
        usage=(
            "%(prog)s {android,linux,windows} [local] [--no-snapshot]\n"
            "       %(prog)s apple {go,gomobile} [local] [--no-snapshot]"
        ),
        epilog=(
            "Use local to build from a sibling Xray-core checkout. "
            "Use --no-snapshot to keep changes to go.mod and go.sum."
        ),
    )
    parser.add_argument("platform", choices=("android", "apple", "linux", "windows"))
    parser.add_argument("options", nargs=argparse.REMAINDER, help=argparse.SUPPRESS)
    command = parser.parse_args(args)
    options = command.options

    if command.platform == "apple":
        apple_builders = {"go": AppleGoBuilder, "gomobile": AppleGoMobileBuilder}
        if not options or options[0] not in apple_builders:
            parser.error("apple requires a build tool: go or gomobile")
        tool, *options = options
        builder_type = apple_builders[tool]
    else:
        builder_type = {
            "android": AndroidBuilder,
            "linux": LinuxBuilder,
            "windows": WindowsBuilder,
        }[command.platform]

    try:
        use_local_xray_core, keep_go_env_snapshot = parse_build_args(options)
    except ValueError as error:
        parser.error(str(error))

    print(sys.argv)
    builder = builder_type(
        build_dir_path(), use_local_xray_core, keep_go_env_snapshot
    )
    builder.build()


if __name__ == "__main__":
    main(sys.argv[1:])
