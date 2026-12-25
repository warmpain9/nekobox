


#include <nekobox/global/QrDecoder.h>

#include <3rdparty/quirc/lib/quirc.h>
#include <qdebug.h>

#include <3rdparty/quirc/lib/quirc_internal.h>

QrDecoder::QrDecoder()
    : m_qr(quirc_new())
{
}

QrDecoder::~QrDecoder()
{
    quirc_destroy(m_qr);
}

QVector<QString> QrDecoder::decode(const QImage &image)
{
    QVector<QString> result;
    if (m_qr == nullptr)
    {
        return result;
    }

    QImage gray = (image.format() == QImage::Format_Grayscale8)
                      ? image
                      : image.convertToFormat(QImage::Format_Grayscale8);
    if (quirc_resize(m_qr, gray.width(), gray.height()) < 0)
    {
        return result;
    }

    uint8_t *rawImage = quirc_begin(m_qr, nullptr, nullptr);
    if (rawImage == nullptr)
    {
        return result;
    }
    const int w = gray.width();
    const int h = gray.height();
    for (int y = 0; y < h; ++y)
    {
        const uint8_t *line = gray.constScanLine(y);
        std::copy(line, line + w, rawImage + y * w);
    }
    quirc_end(m_qr);

    const int count = quirc_count(m_qr);
    if (count < 0)
    {
        return result;
    }

    for (int index = 0; index < count; ++index)
    {
        quirc_code code;
        quirc_extract(m_qr, index, &code);

        quirc_data data;
        const quirc_decode_error_t err = quirc_decode(&code, &data);
        if (err == QUIRC_SUCCESS)
        {
            result.append(QLatin1String((const char *)data.payload));
        }
    }

    return result;
}
