# Güvenlik Politikası

## Desteklenen Sürümler

Güvenlik düzeltmeleri yalnızca [en son sürüm](https://github.com/KilimcininKorOglu/btk-sorgu-go/releases/latest) için yayınlanır.

## Güvenlik Açığı Bildirme

Güvenlik açığını herkese açık bir issue ile bildirmeyin. [Gizli bildirim formunu](https://github.com/KilimcininKorOglu/btk-sorgu-go/security/advisories/new) kullanın. Bildirimi yalnızca siz ve projenin sahibi görür.

Bildirimde şunları yazın:

- Etkilenen sürüm (`/health` yanıtındaki `version` değeri)
- Kurulum şekli (Docker, `install.sh` veya manuel)
- Açığı yeniden oluşturan adımlar
- Açığın etkisi

## Kapsam Dışı

Şunlar bilinen tasarım kararlarıdır ve güvenlik açığı sayılmaz:

- API'de kimlik doğrulama yoktur.
- Uygulamada rate limiting yoktur. Sınır reverse proxy üzerinde tanımlanır.
- `/config` ve `/` endpoint'leri aktif ayarları gösterir.
- `/check` endpoint'i bütün origin'lere açıktır.

Bu konularda alınacak önlemler README içindeki [Güvenlik](README.md#güvenlik) bölümündedir.
