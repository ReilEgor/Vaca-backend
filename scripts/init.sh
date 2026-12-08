#!/bin/sh
# docker-compose.yml mounts this file into the first start of Postgres. It has to exist, otherwise Docker
# creates a directory in its place and Postgres stops. The databases are created by the db-init service
# of docker-compose.vaca.yml.
