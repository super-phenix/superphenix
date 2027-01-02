# Superphenix Controller

This project is a Rest API to control a SPX environment in kubernetes.

## Requirements

- Go : 1.23


## Endpoints

All endpoints start by `/{orgId}/{projectId}` to indicate which organisation and which project 
is concerned by the request.

They are describe in `api/`


## Build

### Docker

You can use the Dockerfile to build an image of the project.  
Or directly using the Makefile at root project.


## Documentations

### Swagger

To update the Swagger docs, run from the root of the repository:
```bash
make swagger
```

To also generate Swagger JSON/YAML for local development (to look at the routes), add `json,yaml` to `--outputTypes` in the root `Makefile`.

