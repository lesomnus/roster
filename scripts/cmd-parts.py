"""Assign top-level cmd tests to runners. Input is go test -list, in Go's order."""

import sys
from pathlib import Path

# These start an ordinary binary with SQLite fixed in the child's environment.
# The go job runs both. Neither the PostgreSQL DSN nor -race reaches the child.
PROCESS_TESTS = {"TestServeStopsOnSigterm", "TestServeRefusesAControlPlaneItWasNotAllowedToMigrate"}
PROBES = ("TestTwoProcessesOnOneDatabase", "TestAConsoleWatchingOneReplicaHearsTheOther")


def split(names, weights):
    # The first name on each list is the PostgreSQL-only test whose pass
    # the caller checks. Keep every subtest with its parent.
    names = [name for name in names if name not in PROCESS_TESTS]
    if not set(PROBES).issubset(names):
        sys.exit("missing a PostgreSQL probe in cmd")
    parts = [[name] for name in PROBES]
    loads = [weights.get(name, 1) for name in PROBES]
    # Longest first, then fill the gaps with ordinary or newly added tests.
    # A tie keeps Go's order. With no weights this simply alternates.
    for name in sorted(names, key=lambda n: -weights.get(n, 1)):
        if name in PROBES:
            continue
        i = 0 if loads[0] <= loads[1] else 1
        parts[i].append(name)
        loads[i] += weights.get(name, 1)
    if sorted(parts[0] + parts[1]) != sorted(names):
        sys.exit("cmd split lost or repeated a test")
    return parts


if __name__ == "__main__":
    mode, part = sys.argv[1:]
    weights = {}
    if mode == "race":
        for line in Path(__file__).with_name("race-times.txt").read_text().splitlines():
            if line and not line.startswith("#"):
                seconds, name = line.split()
                weights[name] = int(seconds)
    names = [line.strip() for line in sys.stdin if line.startswith(("Test", "Fuzz", "Example"))]
    print(*split(names, weights)[int(part) - 1], sep="\n")
