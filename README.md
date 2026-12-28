# BTK Engel Kontrol API

[![CI](https://github.com/KilimcininKorOglu/btk-sorgu-go/actions/workflows/ci.yaml/badge.svg)](https://github.com/KilimcininKorOglu/btk-sorgu-go/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/KilimcininKorOglu/btk-sorgu-go)](https://github.com/KilimcininKorOglu/btk-sorgu-go/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/KilimcininKorOglu/btk-sorgu-go)](go.mod)

Bir domainin Türkiye'de BTK (Bilgi Teknolojileri ve İletişim Kurumu) tarafından DNS üzerinden engellenip engellenmediğini sorgulayan HTTP API servisi. Go ile yazılmıştır, tek bir binary olarak çalışır ve veritabanı gerektirmez.

```bash
curl "http://localhost:8080/check?domain=example.com"
```

## İçindekiler

- [Özellikler](#özellikler)
- [Nasıl Çalışır](#nasıl-çalışır)
- [Gereksinimler](#gereksinimler)
- [Hızlı Başlangıç](#hızlı-başlangıç)
- [API Referansı](#api-referansı)
- [Konfigürasyon](#konfigürasyon)
- [Docker ile Kurulum](#docker-ile-kurulum)
- [Sunucuya Kurulum](#sunucuya-kurulum)
- [Manuel Kurulum](#manuel-kurulum)
- [Servis Yönetimi](#servis-yönetimi)
- [Güvenlik](#güvenlik)
- [Sorun Giderme](#sorun-giderme)
- [Geliştirme](#geliştirme)
- [Release Süreci](#release-süreci)
- [Lisans](#lisans)

## Özellikler

- BTK DNS sunucuları üzerinden domain engel sorgulama
- IPv4 ve IPv6 engel sayfası adreslerini tanıma
- Türkçe karakterli domainleri otomatik olarak punycode biçimine çevirme
- `GET` ve JSON gövdeli `POST` istekleri, JSON response ve sabit hata kodları
- `.env` değişikliklerini servisi yeniden başlatmadan uygulayan hot-reload
- Sağlık kontrolü için `/health`, aktif ayarlar için `/config` endpoint'i
- Tarayıcıdan kullanım için `/check` endpoint'inde CORS desteği
- `SIGINT` ve `SIGTERM` sinyallerinde graceful shutdown
- systemd, nginx, firewall ve isteğe bağlı Let's Encrypt adımlarını içeren Linux kurulum script'i
- `amd64` ve `arm64` için hazır Docker imajı ve Docker Compose dosyası

## Nasıl Çalışır

BTK DNS sunucuları, engellenen bir domain için gerçek IP adresi yerine engel sayfasının IP adresini döndürür. API bu farkı şu adımlarla tespit eder:

1. Girdiden `http://` veya `https://` önekini, path, query ve fragment bölümlerini ve sondaki noktayı çıkarır. Türkçe karakterli domaini punycode biçimine çevirir.
2. Domain formatını doğrular.
3. Domainin IPv4 ve IPv6 adreslerini doğrudan DNS sunucusuna sorar. Makinenin `/etc/hosts` dosyası ve DNS arama ekleri sonucu etkilemez.
4. Sunucu yanıt vermezse veya hata döndürürse sıradaki sunucuyu dener. "Domain yok" yanıtı kesindir ve başka sunucuya sorulmaz.
5. Dönen IP adreslerini `BTK_BLOCKED_IPS` listesiyle karşılaştırır.

`www.` öneki korunur. `www.example.com` ve `example.com` ayrı DNS kayıtlarıdır, bu yüzden ayrı ayrı sorgulanır.

**Kapsam:** API yalnızca DNS tabanlı engelleri tespit eder. IP veya SNI tabanlı engelleri tespit etmez.

## Gereksinimler

| Gereksinim                                                              | Ne zaman gerekir                  |
|-------------------------------------------------------------------------|-----------------------------------|
| `BTK_DNS_SERVERS` sunucularından UDP 53 üzerinden yanıt alabilen bir ağ | Her zaman                         |
| Linux (`amd64` veya `arm64`), systemd, root yetkisi                     | Hazır release'i sunucuya kurarken |
| Docker ve Docker Compose v2                                             | Docker ile kurarken               |
| Go 1.27.5 veya daha yeni bir sürüm                                      | Yalnızca kaynak koddan derlerken  |

> **Ağ erişimi:** Varsayılan DNS sunucuları (`195.175.39.39` ve `195.175.39.40`) Türk Telekom'a aittir ve her ağa yanıt vermez. Türkiye'de bir IP adresi kullanmak tek başına yeterli değildir. Aralık 2026'da yapılan ölçümde Türk Telekom ve Türkiye'deki hosting ağlarının çoğu yanıt aldı. Superonline, TurkNet ve Almanya'daki ağlar yanıt alamadı. UDP yanıtına sığmayan kayıtlar TCP 53 üzerinden yeniden sorulur.

Kurulumdan önce servisin çalışacağı makinede erişimi test edin:

```bash
dig +time=4 +tries=1 +short @195.175.39.39 example.com
```

Komut IP adresi yazdırırsa erişim vardır. Zaman aşımı hatası verirse servis bu ağda her sorguda `DNS çözümlemesi başarısız` hatası döndürür.

## Hızlı Başlangıç

Kaynak koddan derleyip yerelde çalıştırmak için:

```bash
git clone https://github.com/KilimcininKorOglu/btk-sorgu-go.git
cd btk-sorgu-go
cp .env.example .env
make run
```

Windows'ta servisi [Docker ile](#docker-ile-kurulum) çalıştırın veya bu komutları WSL içinde kullanın.

Servis varsayılan olarak 8080 portunda çalışır. Çalıştığını doğrulayın:

```bash
curl "http://localhost:8080/health"
```

Docker kullanmak için [Docker ile Kurulum](#docker-ile-kurulum), sunucuya systemd servisi olarak kurmak için [Sunucuya Kurulum](#sunucuya-kurulum) bölümüne geçin.

## API Referansı

| Endpoint  | Method        | Açıklama                                         |
|-----------|---------------|--------------------------------------------------|
| `/check`  | `GET`, `POST` | Domainin engel durumunu sorgular                 |
| `/check`  | `OPTIONS`     | CORS preflight isteğini yanıtlar                 |
| `/health` | `GET`         | Servis durumunu ve sürümü döndürür               |
| `/config` | `GET`         | Aktif konfigürasyonu döndürür                    |
| `/`       | `GET`         | API adını, sürümü ve endpoint listesini döndürür |

Yanıt gövdeleri JSON biçimindedir. `GET` kabul eden endpoint'ler `HEAD` isteğini de kabul eder.

Aşağıdaki iki yanıt `error_code` alanı içermez:

- Tanımlı olmayan bir path HTTP 404 ve `{"error":"Endpoint bulunamadı"}` döndürür.
- Desteklenmeyen bir method HTTP 405, `Allow` header'ı ve `{"error":"Bu endpoint bu HTTP method'unu desteklemiyor"}` döndürür.

### Domain Sorgulama

Domain, query parametresi veya JSON gövdesi ile gönderilir:

```bash
curl "http://localhost:8080/check?domain=example.com"

curl -X POST "http://localhost:8080/check" \
  -H "Content-Type: application/json" \
  -d '{"domain":"example.com"}'
```

- İkisi birlikte gönderilirse query parametresi geçerli olur.
- `POST` gövdesi en fazla 1024 byte olabilir.
- Domain en fazla 253 karakter olabilir.
- Türkçe karakterli domainler (`çiğköfte.com`) otomatik olarak punycode biçimine (`xn--ikfte-xra1iso.com`) çevrilir. Response'taki `domain` alanı bu biçimi gösterir. Bu domainleri küçük harfle yazın, çünkü dönüşüm standardı `I` harfini `ı` değil `i` olarak okur.
- `curl` ile `GET` isteğinde Türkçe karakterleri `curl -G --data-urlencode "domain=çiğköfte.com" "http://localhost:8080/check"` biçiminde gönderin.
- Port içeren girdiler (`example.com:8443`) geçersiz sayılır.

Engellenen bir domain için örnek response:

```json
{
  "domain": "example.com",
  "timestamp": 1764196530,
  "success": true,
  "is_blocked": true,
  "dns_server": "195.175.39.39",
  "resolved_ips": ["195.175.254.2"],
  "blocked_ip": "195.175.254.2",
  "query_time": "12:34:56.789",
  "response_time_ms": 8.09,
  "server_location": "Turkey_VDS"
}
```

Başarısız bir sorgu için örnek response:

```json
{
  "domain": "gecersiz_domain",
  "timestamp": 1764196530,
  "success": false,
  "is_blocked": false,
  "error": "Geçersiz domain formatı",
  "error_code": "invalid_domain"
}
```

| Alan               | Tip      | Açıklama                                                                  |
|--------------------|----------|---------------------------------------------------------------------------|
| `domain`           | string   | Temizlenmiş domain                                                        |
| `timestamp`        | number   | Sorgu zamanı (Unix, saniye)                                               |
| `success`          | boolean  | Sorgunun tamamlanıp tamamlanmadığı                                        |
| `is_blocked`       | boolean  | Domainin engelli olup olmadığı. Yalnızca `success: true` iken geçerlidir. |
| `dns_server`       | string   | Yanıt veren DNS sunucusu. Port 53 ise yazılmaz.                           |
| `resolved_ips`     | string[] | DNS sunucusunun döndürdüğü IP adresleri                                   |
| `blocked_ip`       | string   | Eşleşen engel adresi. Yalnızca engelli domainlerde bulunur.               |
| `query_time`       | string   | Sorgunun bittiği an, sunucunun yerel saatiyle (Docker'da UTC)             |
| `response_time_ms` | number   | Sorgu süresi (milisaniye)                                                 |
| `server_location`  | string   | `SERVER_LOCATION` değeri                                                  |
| `error`            | string   | Hata açıklaması. Yalnızca `success: false` iken bulunur.                  |
| `error_code`       | string   | Hatanın sabit kodu. Yalnızca `success: false` iken bulunur.               |

`dns_server`, `resolved_ips`, `query_time`, `response_time_ms` ve `server_location` alanları yalnızca `success: true` iken bulunur.

> **Önemli:** Önce `success` alanını kontrol edin. Başarısız bir sorguda `is_blocked` her zaman `false` olur. Bu değer domainin engelsiz olduğunu göstermez.

`/check` için HTTP durum kodları:

| Kod   | Durum                                                                                       |
|-------|---------------------------------------------------------------------------------------------|
| `200` | Sorgu tamamlandı. Sonuç `is_blocked` alanındadır.                                           |
| `400` | Domain boş veya geçersiz, JSON bozuk, gövde çok büyük ya da DNS çözümlemesi başarısız oldu. |

Bütün `400` yanıtlarında hatanın nedeni `error_code` alanındadır. Programınızda `error` metnini değil bu kodu kullanın:

| `error_code`       | Neden                                                        |
|--------------------|--------------------------------------------------------------|
| `domain_required`  | Domain gönderilmedi                                          |
| `invalid_domain`   | Domain formatı geçersiz                                      |
| `invalid_json`     | `POST` gövdesi okunamadı veya 1024 byte sınırını aştı        |
| `domain_not_found` | DNS sunucusu yanıt verdi, ancak domainin IP adresi kaydı yok |
| `dns_unreachable`  | Hiçbir DNS sunucusundan geçerli yanıt alınamadı              |

### Sağlık Kontrolü

`GET /health`

```json
{ "status": "healthy", "timestamp": 1764196530, "version": "1.4.1" }
```

Bu endpoint yalnızca servisin çalıştığını gösterir. BTK DNS sunucularına erişimi kontrol etmez.

### Aktif Konfigürasyon

`GET /config`

```json
{
  "dns_servers": ["195.175.39.39:53", "195.175.39.40:53"],
  "blocked_ips": ["195.175.254.2", "2a01:358:4014:a00::3"],
  "server_location": "Turkey_VDS",
  "hot_reload": true
}
```

`hot_reload`, servisin çalışma dizininde `.env` dosyası varsa `true` olur.

## Konfigürasyon

Ayarlar, servisin çalışma dizinindeki `.env` dosyasından veya aynı adlı environment variable'lardan okunur. Örnek dosya: [`.env.example`](.env.example).

| Değişken          | Varsayılan                           | Hot-reload | Açıklama                                                              |
|-------------------|--------------------------------------|------------|-----------------------------------------------------------------------|
| `PORT`            | `8080`                               | Hayır      | HTTP portu                                                            |
| `SERVER_LOCATION` | `Unknown`                            | Evet       | Response'a eklenen konum bilgisi. Boşluklar `_` karakterine çevrilir. |
| `BTK_DNS_SERVERS` | `195.175.39.39,195.175.39.40`        | Evet       | Virgülle ayrılmış DNS sunucuları. Port yazılmazsa `:53` eklenir.      |
| `BTK_BLOCKED_IPS` | `195.175.254.2,2a01:358:4014:a00::3` | Evet       | Virgülle ayrılmış engel sayfası IPv4 ve IPv6 adresleri                |

**Öncelik**

- `.env` içindeki değerler, aynı adlı environment variable'ların yerine geçer.
- `.env` dosyası zorunlu değildir. Dosya yoksa environment variable'lar, onlar da yoksa varsayılan değerler kullanılır.
- `.env` okunamazsa veya biçimi bozuksa servis log'a `[WARN]` yazar ve environment variable'larla çalışmaya devam eder.

**Hot-reload**

- `.env` dosyası iki saniyede bir kontrol edilir ve değişiklikler otomatik uygulanır.
- `PORT` değişikliği için servisi yeniden başlatın.
- `.env` dosyasından silinen bir satırın eski değeri, servis yeniden başlatılana kadar geçerli kalır.

**Değer yazarken**

- Geçersiz bir DNS sunucusu veya engel adresi log'a `[WARN]` ile yazılır ve atlanır. Listede geçerli değer kalmazsa önceki liste geçerli kalır.
- IPv6 adreslerini kısa veya uzun biçimde yazabilirsiniz. Portlu bir IPv6 DNS sunucusunu köşeli parantezle yazın (`[2001:db8::1]:5353`).
- En fazla iki DNS sunucusu tanımlayın. Her sunucu için zaman aşımı 5 saniyedir ve bir response en fazla 15 saniye sürebilir. Üç sunucu da yanıt vermezse bağlantı, hata mesajı gönderilmeden kapanır.

## Docker ile Kurulum

`compose.yaml` dosyasını boş bir dizine indirin ve servisi başlatın:

```bash
mkdir btk-sorgu && cd btk-sorgu
curl -fsSLO https://raw.githubusercontent.com/KilimcininKorOglu/btk-sorgu-go/main/compose.yaml
docker compose up -d
curl "http://127.0.0.1:8630/health"
```

İmaj `ghcr.io/kilimcininkoroglu/btk-sorgu-go` adresinden indirilir. Container root olmayan bir kullanıcıyla ve salt okunur dosya sistemiyle çalışır.

Ayarları değiştirmek için `compose.yaml` ile aynı dizinde bir `.env` dosyası oluşturun:

| Değişken                                                | Varsayılan  | Açıklama                                         |
|---------------------------------------------------------|-------------|--------------------------------------------------|
| `BTK_SORGU_PORT`                                        | `8630`      | Host üzerindeki port                             |
| `BTK_SORGU_BIND`                                        | `127.0.0.1` | Portun açılacağı host adresi                     |
| `BTK_SORGU_TAG`                                         | `latest`    | İmaj sürümü, `v` öneki olmadan (örneğin `X.Y.Z`) |
| `SERVER_LOCATION`, `BTK_DNS_SERVERS`, `BTK_BLOCKED_IPS` |             | [Konfigürasyon](#konfigürasyon) bölümündeki gibi |

- Docker'da hot-reload çalışmaz. `.env` dosyasını değiştirdikten sonra `docker compose up -d` komutunu yeniden çalıştırın.
- `PORT` değişkeni Docker'da kullanılmaz. Portu `BTK_SORGU_PORT` ile değiştirin.
- Servise başka makinelerden erişmek için önüne HTTPS sağlayan bir reverse proxy koyun. `BTK_SORGU_BIND=0.0.0.0` portu doğrudan ağa açar ve Docker'ın açtığı portlar `ufw` kurallarını atlar.

Yeni sürüme geçmek ve log'ları izlemek için:

```bash
docker compose pull && docker compose up -d    # Güncelleme
docker compose logs -f                         # Canlı log
```

İmajı kaynak koddan derlemek için repo dizininde `make docker-up` komutunu çalıştırın. `make docker-down` container'ı kaldırır. Bu dizindeki `compose.override.yaml` dosyası hazır imaj yerine yerel derlemeyi seçer.

## Sunucuya Kurulum

`install.sh` hazır release'i indirir ve servisi çalışır duruma getirir.

| Dağıtım ailesi                               | Firewall    | Servis kullanıcısı |
|----------------------------------------------|-------------|--------------------|
| Debian, Ubuntu                               | `ufw`       | `www-data`         |
| RHEL, CentOS, Rocky Linux, AlmaLinux, Fedora | `firewalld` | `nobody`           |

Script'i indirin, inceleyin ve root yetkisiyle çalıştırın:

```bash
curl -fsSLO https://raw.githubusercontent.com/KilimcininKorOglu/btk-sorgu-go/main/install.sh
less install.sh
sudo bash install.sh
```

Script şu adımları uygular:

1. Dağıtımı ve işlemci mimarisini algılar.
2. Release arşivini indirir ve SHA256 değerini `checksums.txt` ile doğrular. Doğrulama yapılamazsa kurulum durur.
3. Binary'yi ve `.env` dosyasını `/opt/btk-sorgu-go` dizinine kurar. Mevcut `.env` dosyasını değiştirmez.
4. `btk-sorgu` systemd servisini oluşturur ve başlatır.
5. nginx'i IPv4 ve IPv6 üzerinde 80 portundan `127.0.0.1:8080` adresine reverse proxy olarak ayarlar. SELinux açıksa nginx'in bu adrese bağlanması için `httpd_can_network_relay` iznini verir.
6. Firewall'da 80 ve 443 portlarını açar.
7. İstenirse Let's Encrypt sertifikası alır ve otomatik yenilemeyi açar.
8. Servisin ve nginx'in `/health` isteğine yanıt verdiğini kontrol eder.

> **Çalıştırmadan önce kontrol edin:**
>
> - Firewall (`ufw` veya `firewalld`) kapalıysa script onu etkinleştirir. Öncesinde `sshd` ayarındaki SSH portlarına izin verir. Port okunamazsa firewall etkinleştirilmez ve kurulum durur. Sunucuda SSH dışında dışarıya açık servisler varsa portlarına önceden izin verin.
> - Debian ve Ubuntu'da nginx'in varsayılan sitesi (`/etc/nginx/sites-enabled/default`) kaldırılır.
> - `DOMAIN` verilmezse API, nginx'in 80 portundaki varsayılan sitesi olur. RHEL 8 ailesinde bunun için `/etc/nginx/nginx.conf` içindeki `default_server` ifadesi kaldırılır ve dosyanın eski hali `nginx.conf.btk-sorgu.bak` adıyla saklanır.
> - nginx ayarı 8080 portuna göre yazılır. `PORT` değerini değiştirirseniz nginx içindeki `proxy_pass` adresini de güncelleyin.

### Kurulum Seçenekleri

| Değişken     | Açıklama                                                                     |
|--------------|------------------------------------------------------------------------------|
| `VERSION`    | Kurulacak release tag'i. Boşsa en son sürüm kurulur.                         |
| `DOMAIN`     | nginx `server_name` değeri ve sertifika alınacak domain                      |
| `EMAIL`      | Let's Encrypt iletişim adresi. Boşsa sertifika e-posta kaydı olmadan alınır. |
| `ENABLE_SSL` | `1` ise HTTPS kurulur. `DOMAIN` gerektirir.                                  |

Belirli bir sürümü kurmak için tag'i argüman olarak verin:

```bash
sudo bash install.sh v1.4.1
```

HTTPS ile, soru sormadan kurmak için:

```bash
sudo DOMAIN=sorgu.example.com EMAIL=admin@example.com ENABLE_SSL=1 bash install.sh
```

`ENABLE_SSL` verilmezse script terminalde HTTPS kurulumunu sorar. Sertifika alınamazsa kurulum durmaz ve servis HTTP üzerinden çalışır.

### Ayarları Değiştirme

Ayarlar `/opt/btk-sorgu-go/.env` dosyasındadır. Dosyanın sahibi `root` olduğu için `sudo` ile düzenleyin:

```bash
sudo nano /opt/btk-sorgu-go/.env
```

`PORT` dışındaki değişiklikler birkaç saniye içinde uygulanır. Değişkenler [Konfigürasyon](#konfigürasyon) bölümündedir.

### Güncelleme

Script'in güncel halini indirip yeniden çalıştırın. Yeni binary kurulur ve servis yeniden başlatılır.

```bash
curl -fsSLO https://raw.githubusercontent.com/KilimcininKorOglu/btk-sorgu-go/main/install.sh
sudo bash install.sh
```

`.env` dosyanız ve nginx site dosyanız korunur, bu yüzden HTTPS ve elle eklediğiniz nginx ayarları güncellemeden etkilenmez.

Eski sürümlerin yazdığı site dosyası yalnızca IPv4 dinler. IPv6 için dosyadaki `listen 80;` satırının altına `listen [::]:80;` satırını ekleyin.

nginx site dosyası yalnızca `DOMAIN` ile dosyada bulunmayan bir domain verirseniz baştan yazılır. Bu durumda HTTPS için `ENABLE_SSL=1` değerini de verin ve elle eklediğiniz satırları yeniden ekleyin.

## Manuel Kurulum

Bu bölüm yalnızca binary'yi ve systemd servisini kurar. Reverse proxy, firewall ve HTTPS ayarlarını ayrıca yapmanız gerekir. Komutlar Debian ve Ubuntu içindir.

1. Release arşivini indirin ve doğrulayın. ARM sunucularda `ARCH=arm64` kullanın.

   ```bash
   ARCH=amd64
   BASE=https://github.com/KilimcininKorOglu/btk-sorgu-go/releases/latest/download
   curl -fsSLO "$BASE/btk-sorgu-go_linux_${ARCH}.tar.gz"
   curl -fsSLO "$BASE/checksums.txt"
   sha256sum --check --ignore-missing checksums.txt
   tar -xzf "btk-sorgu-go_linux_${ARCH}.tar.gz"
   ```

2. Dosyaları yerleştirin.

   ```bash
   sudo install -d -m 0755 /opt/btk-sorgu-go
   sudo install -m 0755 btk-sorgu "/opt/btk-sorgu-go/btk-sorgu_linux_${ARCH}"
   sudo install -m 0640 -g www-data .env.example /opt/btk-sorgu-go/.env
   ```

   Dosyaların sahibi `root` olmalıdır. Servis hesabı `.env` dosyasını yalnızca okur.

3. `/opt/btk-sorgu-go/.env` dosyasını düzenleyin. Değişkenler [Konfigürasyon](#konfigürasyon) bölümündedir.

4. `/etc/systemd/system/btk-sorgu.service` dosyasını oluşturun. `<arch>` yerine `amd64` veya `arm64` yazın.

   ```ini
   [Unit]
   Description=BTK Engel Kontrol API
   Documentation=https://github.com/KilimcininKorOglu/btk-sorgu-go
   After=network.target network-online.target
   Wants=network-online.target

   [Service]
   Type=simple
   User=www-data
   Group=www-data
   WorkingDirectory=/opt/btk-sorgu-go
   ExecStart=/opt/btk-sorgu-go/btk-sorgu_linux_<arch>
   Restart=always
   RestartSec=5
   EnvironmentFile=/opt/btk-sorgu-go/.env
   NoNewPrivileges=true
   ProtectSystem=strict
   ProtectHome=true
   PrivateTmp=true
   StandardOutput=journal
   StandardError=journal
   SyslogIdentifier=btk-sorgu

   [Install]
   WantedBy=multi-user.target
   ```

5. Servisi başlatın.

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable --now btk-sorgu
   curl "http://127.0.0.1:8080/health"
   ```

Yeni sürüme geçmek için 1. adımı tekrarlayın, 2. adımda yalnızca binary'yi kopyalayan komutu çalıştırın ve servisi `sudo systemctl restart btk-sorgu` ile yeniden başlatın. `.env.example` satırını tekrar çalıştırmayın, çünkü mevcut `.env` dosyanızın üzerine yazar.

RHEL ailesinde şu farkları uygulayın:

- `.env` için kullanılan `install` komutunda ve unit dosyasında `www-data` yerine `nobody` kullanın.
- `ProtectSystem=full` yazın.
- nginx kullanıyorsanız servise bağlanmasına izin verin: `sudo setsebool -P httpd_can_network_relay 1`. İzin yoksa nginx 502 döndürür.
- SELinux binary'nin çalışmasını engellerse dosya etiketini ayarlayın:

  ```bash
  sudo semanage fcontext -a -t bin_t "/opt/btk-sorgu-go/btk-sorgu_linux_<arch>"
  sudo restorecon -v "/opt/btk-sorgu-go/btk-sorgu_linux_<arch>"
  ```

## Servis Yönetimi

```bash
sudo systemctl status btk-sorgu     # Durum
sudo systemctl restart btk-sorgu    # Yeniden başlatma
sudo journalctl -u btk-sorgu -f     # Canlı log
```

Servis durdurulunca yeni bağlantı kabul etmez ve devam eden isteklerin bitmesini en fazla 30 saniye bekler.

## Güvenlik

API'de kimlik doğrulama yoktur. Servisi internete açmadan önce şunları değerlendirin:

- **Port erişimi:** Servis bütün ağ arayüzlerini dinler. `install.sh` firewall'da 8080 portunu açmaz. Manuel kurulumda bu portu dışarıya kapatın. Docker kurulumunda port yalnızca `127.0.0.1` adresine açılır.
- **Rate limiting:** Her geçerli `/check` isteği dışarıya DNS sorgusu gönderir ve uygulamada istek sınırı yoktur. Sınırı reverse proxy üzerinde tanımlayın (örneğin nginx `limit_req`). `install.sh` bu sınırı eklemez.
- **`/config` ve `/` endpoint'leri:** DNS sunucularını ve engel adreslerini herkese gösterir. Gerekirse erişimi reverse proxy üzerinde kısıtlayın.
- **CORS:** `/check` bütün origin'lere açıktır (`Access-Control-Allow-Origin: *`).

Güvenlik açığı bildirmek için [SECURITY.md](SECURITY.md) dosyasındaki adımları izleyin.

## Sorun Giderme

| Belirti                                        | Olası neden                                                                                                              | Çözüm                                                                                                                                                               |
|------------------------------------------------|--------------------------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `dns_unreachable` hatası                       | DNS sunucuları bulunduğunuz ağa yanıt vermiyor                                                                           | Servis log'unda `i/o timeout` varsa sorun ağ erişimidir. [Gereksinimler](#gereksinimler) bölümündeki `dig` testini yapın ve servisi yanıt alan bir ağda çalıştırın. |
| Engelli bir domain `is_blocked: false` dönüyor | Engel DNS tabanlı değil, engel adresi listede yok veya `BTK_DNS_SERVERS` engel uygulamayan bir DNS sunucusunu gösteriyor | `resolved_ips` değerini inceleyin. Yeni bir engel adresi varsa `BTK_BLOCKED_IPS` listesine ekleyin.                                                                 |
| `curl: (52) Empty reply from server` hatası    | İkiden fazla DNS sunucusu tanımlı ve sunucular yanıt vermiyor                                                            | `BTK_DNS_SERVERS` listesinde en fazla iki sunucu bırakın.                                                                                                           |
| nginx 502 döndürüyor                           | Servis çalışmıyor veya SELinux nginx'in bağlantısını engelliyor                                                          | `systemctl status btk-sorgu` ile servisi kontrol edin. RHEL ailesinde `sudo setsebool -P httpd_can_network_relay 1` komutunu çalıştırın.                            |
| `.env` değişikliği uygulanmıyor                | Dosyanın biçimi bozuk, değer geçersiz veya değişen ayar `PORT`                                                           | Log'da `[WARN]` satırı arayın. `PORT` için servisi yeniden başlatın.                                                                                                |

## Geliştirme

Geliştirme komutları Linux ve macOS'ta `make` ile çalışır:

| Komut               | Açıklama                                                                   |
|---------------------|----------------------------------------------------------------------------|
| `make help`         | Hedefleri listeler                                                         |
| `make build`        | Çalıştığı platform için `bin/btk-sorgu_<GOOS>_<GOARCH>` binary'sini derler |
| `make run`          | Derler ve servisi başlatır                                                 |
| `make test`         | Bütün testleri çalıştırır                                                  |
| `make test-race`    | Testleri race detector ile çalıştırır                                      |
| `make test-cover`   | Testleri coverage ile çalıştırır                                           |
| `make test-verbose` | Testleri ayrıntılı çıktıyla çalıştırır                                     |
| `make test-one`     | `NAME` ile verilen tek testi çalıştırır                                    |
| `make version`      | Derler ve sürüm bilgisini yazdırır                                         |
| `make docker-up`    | İmajı kaynak koddan derler ve container'ı başlatır                         |
| `make docker-down`  | Container'ı durdurur ve kaldırır                                           |
| `make bench`        | Benchmark'ları çalıştırır                                                  |
| `make fmt`          | Kaynak dosyalarını formatlar                                               |
| `make vet`          | `go vet` çalıştırır                                                        |
| `make cyclo`        | Cyclomatic complexity değeri 10'u aşan bir fonksiyon varsa hata verir      |
| `make lint`         | `fmt`, `vet` ve `cyclo` hedeflerini çalıştırır. Dosyaları değiştirebilir.  |
| `make security`     | `gosec` ve `govulncheck` ile güvenlik taraması yapar                       |
| `make clean`        | Build çıktısını siler                                                      |

Tek bir testi veya adı aynı kelimeyle başlayan testleri çalıştırmak için:

```bash
make test-one NAME=TestCleanDomain
make test-one NAME='TestReload.*'
```

Testler internet erişimi gerektirmez, DNS testleri yerel bir sahte sunucu kullanır. Uygulama kodu `main.go`, testler `main_test.go` ve `dns_test.go` dosyalarındadır.

## Release Süreci

Sürüm numarası yalnızca git tag'inden gelir ve derleme sırasında binary'ye yazılır. Bir binary'nin sürümünü, commit'ini ve derleme tarihini `--version` ile görebilirsiniz:

```bash
/opt/btk-sorgu-go/btk-sorgu_linux_amd64 --version
```

`v*` biçimindeki bir tag push edildiğinde GitHub Actions, GoReleaser ile yeni bir release yayınlar. Release metni [CHANGELOG.md](CHANGELOG.md) dosyasındaki ilgili bölümden alınır. O sürümün bölümü yoksa release yayınlanmaz. Release şu dosyaları içerir:

- `btk-sorgu-go_linux_amd64.tar.gz`
- `btk-sorgu-go_linux_arm64.tar.gz`
- `checksums.txt`

Aynı tag için `amd64` ve `arm64` Docker imajı da `X.Y.Z`, `X.Y` ve `latest` etiketleriyle GitHub Container Registry'ye yüklenir.

Diğer platformlar için kaynak koddan derleyin.

## Lisans

Bu proje [MIT Lisansı](LICENSE) ile yayınlanır.
