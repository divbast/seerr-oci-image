# SPDX-License-Identifier: BSD-2-Clause
# SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

# The images the acceptance suite runs beside Seerr's, each pinned by tag
# and digest. Nothing builds this file: the suite reads each FROM's image
# by its stage name, and Renovate's dockerfile manager reads it as it reads
# any Dockerfile, so the pins move as the Containerfile's do.

# TestPostgres's database: PostgreSQL's official image, at 18, the major
# Seerr's own compose.postgres.yaml runs. Not Docker's hardened one:
# divbast/ci's test jobs run with no registry login, by design, since they
# run the image under test alone, and dhi.io refuses an anonymous pull;
# docker.io's official images take one. It takes POSTGRES_USER,
# POSTGRES_PASSWORD and POSTGRES_DB, and runs as any uid it is given.
FROM docker.io/library/postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328 AS postgres
