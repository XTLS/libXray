# main.py
import argparse
import os
import sys

from app.android import AndroidBuilder
from app.apple_go import AppleGoBuilder
from app.apple_gomobile import AppleGoMobileBuilder
from app.build import Builder
from app.linux import LinuxBuilder
from app.windows import WindowsBuilder

LOCAL_ARG = "local"
NO_SNAPSHOT_ARG = "--no-snapshot"
HELP_FLAGS = ("-h", "--help")

BUILDERS = {
    "android": AndroidBuilder,
    "linux": LinuxBuilder,
    "windows": WindowsBuilder,
}
APPLE_BUILDERS = {"go": AppleGoBuilder, "gomobile": AppleGoMobileBuilder}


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


def parse_target(
    parser: argparse.ArgumentParser, args: list[str]
) -> tuple[type[Builder], bool, bool]:
    if args and args[0].startswith("-"):
        parser.error(f"unsupported argument: {args[0]}")
    platform = parser.parse_args(args[:1]).platform
    options = args[1:]
    if platform == "apple":
        if not options or options[0] not in APPLE_BUILDERS:
            parser.error(f"apple requires a build tool: {' or '.join(APPLE_BUILDERS)}")
        tool, *options = options
        builder_type = APPLE_BUILDERS[tool]
    else:
        builder_type = BUILDERS[platform]

    try:
        use_local_xray_core, keep_go_env_snapshot = parse_build_args(options)
    except ValueError as error:
        parser.error(str(error))
    return builder_type, use_local_xray_core, keep_go_env_snapshot


def main(args: list[str]) -> None:
    platforms = ",".join(BUILDERS)
    tools = ",".join(APPLE_BUILDERS)
    parser = argparse.ArgumentParser(
        description="Build libXray native artifacts.",
        allow_abbrev=False,
        usage=(
            f"%(prog)s {{{platforms}}} [local] [--no-snapshot]\n"
            f"       %(prog)s apple {{{tools}}} [local] [--no-snapshot]"
        ),
        epilog=(
            "Use local to build from a sibling Xray-core checkout. "
            "Use --no-snapshot to recreate go.mod and go.sum without "
            "restoring them, even if the build fails."
        ),
    )
    parser.add_argument("platform", choices=(*BUILDERS, "apple"))

    if "--" in args:
        parser.error("unsupported argument: --")

    # Only an exact, trailing flag requests help. argparse also accepts
    # -help and -hh as short-option clusters starting with -h.
    if args and args[-1] in HELP_FLAGS:
        target = args[:-1]
        if target and target != ["apple"]:
            parse_target(parser, target)
        parser.print_help()
        return

    builder_type, use_local_xray_core, keep_go_env_snapshot = parse_target(parser, args)
    print([sys.argv[0], *args])
    builder = builder_type(
        build_dir_path(), use_local_xray_core, keep_go_env_snapshot
    )
    builder.build()


if __name__ == "__main__":
    main(sys.argv[1:])
