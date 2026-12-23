#!/usr/bin/env bash
# Compila aquí y envía al servidor solo las imágenes y compose.yml.
# Uso: ./deploy.sh [usuario@servidor]   (o DEPLOY_HOST en .env; ver .env.example)
# pipefail: sin él, un fallo de `docker save` queda tapado por el resto del pipe.
set -euo pipefail
cd "$(dirname "$0")"
# Solo se despliega lo que está en GitHub y al día: así el server corre un commit que existe allá y se puede rehacer.
# FORZAR=1 lo salta en una emergencia. VERSION en el server dice rama@commit (y si fue forzado o quedó sin verificar).
v="$(git rev-parse --abbrev-ref HEAD)@$(git rev-parse --short HEAD)"
if [ -z "${FORZAR:-}" ]; then
  [ -z "$(git status --porcelain)" ] || { echo "deploy: hay cambios sin commit (FORZAR=1 para desplegar igual)" >&2; exit 1; }
  git fetch -q || { echo "deploy: no se pudo consultar GitHub (FORZAR=1 para desplegar igual)" >&2; exit 1; }
  u=$(git rev-parse -q --verify '@{u}') || { echo "deploy: la rama no sigue a ninguna de GitHub (FORZAR=1 para desplegar igual)" >&2; exit 1; }
  [ "$(git rev-parse HEAD)" = "$u" ] || { echo "deploy: la rama no está igual a GitHub: haz push o pull (FORZAR=1 para desplegar igual)" >&2; exit 1; }
else
  v="$v-forzado$([ -z "$(git status --porcelain)" ] || echo -sucio)"
fi
[ -f .env ] && . ./.env
HOST=${1:-${DEPLOY_HOST:?Uso: ./deploy.sh usuario@servidor (o DEPLOY_HOST en .env)}}
DIR=/srv/apps/palobox
DATA=${DATA_PATH:-/srv/palobox}
# Una sola conexión SSH para todo: la contraseña se pide una vez.
SSH="ssh -o ControlMaster=auto -o ControlPath=/tmp/palobox-deploy-%C -o ControlPersist=60"

# --pull: trae la última versión de la imagen base (parches de seguridad); los tests y el healthcheck frenan una rotura.
docker build --pull -t palobox .
docker build --pull -t palobox-spotdl spotdl
# Solo se envían las imágenes que cambiaron. El ID cambia en cada build aunque el contenido sea igual
# (lleva la fecha de creación), así que se comparan configuración y capas. Sin gzip: las capas ya van
# comprimidas (medido: 1:1) y por el Wi-Fi del servidor cada byte cuenta.
SIG='{{json .Config}}{{.RootFS.Layers}}'
send=() # se envía solo :latest: `docker save palobox` a secas manda todas las etiquetas, también palobox:e2e (la imagen de prueba)
for img in palobox palobox-spotdl; do
  [ "$(docker image inspect -f "$SIG" $img)" = "$($SSH "$HOST" "docker image inspect -f '$SIG' $img 2>/dev/null" || true)" ] || send+=("$img")
done
if [ ${#send[@]} -gt 0 ]; then
  echo "deploy: enviando ${send[*]}"
  docker save "${send[@]/%/:latest}" | $SSH "$HOST" "docker load"
else
  echo "deploy: las imágenes del servidor ya están al día"
fi
$SSH "$HOST" "mkdir -p $DIR && cat > $DIR/compose.yml" < compose.yml
# compose lee ADMIN, DATA_PATH y TZ del .env que tenga al lado.
# 600: lleva secretos. umask para cuando se crea, chmod para el que ya estaba.
if [ -f .env ]; then $SSH "$HOST" "umask 077 && cat > $DIR/.env && chmod 600 $DIR/.env" < .env; fi
# Token app↔spotDL: se genera una sola vez en el servidor y nunca sale de ahí.
# También las carpetas que monta spotDL: si faltan, Docker las crearía como root.
$SSH "$HOST" "set -e; cd $DIR && mkdir -p secrets && chmod 700 secrets
  [ -s secrets/spotdl.token ] || (umask 022; head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \\n' > secrets/spotdl.token)
  [ -e secrets/gemini.key ] || (umask 022; : > secrets/gemini.key) # compose exige el archivo; vacío = sin Gemini
  [ -e secrets/push.json ] || (umask 022; : > secrets/push.json) # vacío = la app de Android no se despierta sola
  mkdir -p $DATA/media/musica $DATA/.palobox/spotdl"
# --wait espera al healthcheck de compose.yml; el límite evita quedarse colgado si la app se reinicia en bucle.
$SSH "$HOST" "echo '$v sin verificar' > $DIR/VERSION" # si lo que sigue falla, ya corre lo nuevo sin pasar el chequeo
if ! $SSH "$HOST" "cd $DIR && docker compose up -d --remove-orphans --wait --wait-timeout 180"; then
  echo "deploy: la versión nueva no arrancó. La imagen anterior NO se borró." >&2
  echo "Logs: ssh $HOST 'cd $DIR && docker compose logs --tail 50'" >&2
  exit 1
fi
$SSH "$HOST" "echo $v > $DIR/VERSION" # qué corre en el server
# prune: borra la versión anterior de la imagen, que queda sin etiqueta tras cada despliegue.
$SSH "$HOST" "docker image prune -f"
