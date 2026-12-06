# Endurecimiento del túnel de Cloudflare (PaloBox · PaloCloud · Hub)

Objetivo: que exponer por Cloudflare no sea más débil que Tailscale frente a un atacante externo.
Lo más sensible son las **fotos y videos de PaloCloud**.

> **Estado (2026-12-05):** el endurecimiento que se hizo fue en el **login**, no en el borde: PaloCloud tiene
> verificación en dos pasos (passkeys, app autenticadora y códigos de recuperación) y Hub la hereda. PaloBox todavía
> no. Cloudflare Access, mTLS y WAF, descritos abajo, **no están configurados**: quedan como capa opcional.

## Modelo: defensa en capas

```
Internet ─▶ [Cloudflare Access + mTLS]  (borde: identidad + certificado de dispositivo)
          └▶ [WAF / rate limiting]      (borde: bots, fuerza bruta, exploits)
            └▶ [túnel cloudflared]       (origen oculto, sin puertos públicos)
              └▶ [login propio de cada app + freno antifuerza-bruta]  (app)
```

El borde bloquea TODO lo no autenticado antes de llegar al origen (como Tailscale). El login de cada
app queda como segunda capa independiente — **no se quita**: si Cloudflare fallara, la app sigue
pidiendo contraseña.

**Límite conocido:** Cloudflare termina el TLS en su borde, así que *técnicamente* podría ver el
contenido. Access lo hace casi imposible para un externo, pero no oculta el contenido de Cloudflare.
Para "ni Cloudflare": solo Tailscale/E2E (no es este camino).

---

## Paso a paso (panel de Cloudflare → Zero Trust)

Los nombres del panel pueden variar un poco; la ruta general es estable.

### 1. Proveedor de identidad + MFA
- Zero Trust → Settings → Authentication → agrega **Google** (u otro IdP) como login method.
- Exige MFA en la cuenta de Google de cada persona (tú y tu pareja).

### 2. Access Applications (los tres hostnames)
Para cada uno: `palobox.dpdns.org`, `cloud.palobox.dpdns.org`, `hub.palobox.dpdns.org`:
- Zero Trust → Access → Applications → **Add a self-hosted application**.
- Application domain = el hostname.
- **Policy "Allow"** con regla **Emails** = solo tu correo y el de tu pareja (lista blanca).
- Session duration larga para que la PWA no pida login a diario (p. ej. 30 días).
- Resultado: quien no esté en la lista no pasa del borde; el origen ni se entera.

### 3. mTLS (certificado de cliente por dispositivo) — la capa tipo "llave de dispositivo"
- Zero Trust → Settings → Network/Resources → **Mutual TLS** → sube (o crea) una **CA raíz** propia y
  asóciala a los tres hostnames.
- Emite un **certificado de cliente por dispositivo** (tu iPhone, el de tu pareja, tu PC) firmado por
  esa CA.
- En cada Access Policy, **agrega la condición "Valid Certificate"** (require mTLS). Así solo pasan los
  dispositivos con el certificado instalado — equivalente a la llave de dispositivo de Tailscale.
- Instalación del certificado:
  - **iOS**: instala el `.p12` como perfil de configuración (Ajustes → VPN y gestión de dispositivos);
    Safari lo presenta al conectar.
  - **PC**: impórtalo al llavero del navegador/SO.
- Con esto son **dos factores**: algo que tienes (certificado) + algo que sabes (login de Google/app).
- *Alternativa* a mTLS: el cliente **WARP** de Cloudflare (enrola el dispositivo, como Tailscale) — más
  fuerte con postura de dispositivo, pero es instalar una app; si vas a instalar app, evalúa Tailscale.

### 4. Service token para la ingesta de SMS (Hub)
El atajo de iOS no tiene navegador ni certificado de usuario, así que no puede pasar Access normal:
- Zero Trust → Access → **Service Auth** → crea un **Service Token** (Client ID + Secret).
- En la Access Application de `hub.palobox.dpdns.org`, agrega una **policy "Service Auth"** que permita
  ese token **solo para la ruta `/api/ingesta`** (o una app con path `/api/ingesta`).
- En el atajo de iOS: además de `X-Ingesta: <token>`, agrega las cabeceras
  `CF-Access-Client-Id` y `CF-Access-Client-Secret`. Así el atajo pasa el borde por token, y Hub valida
  su propio `X-Ingesta` como segunda capa.

### 5. WAF y abuso (borde)
- Security → WAF → activa las **Managed Rules** (Cloudflare OWASP core).
- **Rate limiting** sobre `/api/login` (p. ej. 10 intentos / 10 min por IP): refuerza el freno que ya
  tiene la app.
- **Bot Fight Mode** (o Super Bot Fight) para escáneres automáticos.

### 6. Blindar la cuenta de Cloudflare (ahora es la llave maestra)
- MFA con **llave física (FIDO2)** en la cuenta de Cloudflare: quien tome la cuenta puede quitar Access.
- Revisa que el **token del túnel** (`secrets/cloudflared.token`) esté 600 y no se filtre.

---

## Consideraciones que no se pueden saltar

- **App Android TWA de PaloBox**: es un WebView; con Access, o pasa por el login de Google en el
  WebView, o le instalas el certificado de cliente al dispositivo. Pruébalo antes de bloquear.
- **Flujo de invitaciones** (fijar contraseña de una cuenta nueva): el correo de la persona debe estar
  **primero** en la lista blanca de Access; si no, ni llega a la pantalla de invitación.
- **Healthchecks internos** (`/api/version`): corren dentro de la red Docker (`127.0.0.1`), no pasan por
  Cloudflare → Access **no** los afecta. No hay que exceptuar nada.
- **Compartir álbumes** de PaloCloud: hoy es entre cuentas del sistema (todas detrás de Access), así que
  Access no lo rompe. Si algún día agregas enlaces públicos de compartir, Access los bloquearía.

## Opcional avanzado (defensa en profundidad en el origen)
Validar en cada app el JWT que Access inyecta (`Cf-Access-Jwt-Assertion`) contra las llaves públicas del
equipo, por si alguien alcanzara el origen desde dentro de la red Docker. Hoy el origen no es alcanzable
desde fuera (sin puertos públicos), así que es opcional. Si se adopta, las apps podrían incluso **confiar
en la identidad de Access** (`Cf-Access-Authenticated-User-Email`) y soltar su propio login — otra
decisión, más grande.

## Verificación
1. Navegador **sin certificado** y con un correo fuera de la lista → **bloqueado** en el borde (no ves
   ni el login de la app).
2. Dispositivo **con certificado** y correo en la lista → pasa Access, luego el login de la app.
3. `curl` a `/api/ingesta` **sin** el service token → bloqueado por el borde; **con** el token y
   `X-Ingesta` → crea el movimiento.
4. Fuerza bruta a `/api/login` → frenada por el rate limiting del borde y por el freno de la app.
