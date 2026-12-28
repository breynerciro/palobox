FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /palobox .

FROM alpine:3.25
# vips: carátulas a partir de cover.jpg/png/webp. ffmpeg: carátulas incrustadas, etiquetas y audio.
RUN apk add --no-cache vips-tools ffmpeg tzdata
COPY --from=build /palobox /usr/local/bin/palobox
# La app de Android que ofrece /app (landing.go). android/build.sh la deja lista con su versión antes de desplegar.
# Es opcional: con [k] y [n] la copia no falla si no está (LICENSE siempre está), y /app no la ofrece.
COPY LICENSE android/app-release-signed.ap[k] android/app-versio[n] /usr/share/palobox/
RUN cd /usr/share/palobox && if [ -f app-release-signed.apk ]; then mv app-release-signed.apk palobox.apk; mv app-version palobox.apk.version; fi
ENV DATA_DIR=/data TZ=America/Bogota
EXPOSE 8080
# Mismo UID que el dueño de los datos en el servidor: la música queda a su nombre y Samba la ve.
USER 1000:1000
ENTRYPOINT ["palobox"]
