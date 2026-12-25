



#include <QThread>
#include <nekobox/api/RPC.h>
#include <nekobox/ui/mainwindow_interface.h>
#include <nekobox/stats/connections/connectionLister.hpp>
#include <nekobox/global/GuiUtils.hpp>

namespace Stats
{
    ConnectionLister* connection_lister = new ConnectionLister();

    ConnectionLister::ConnectionLister()
    {
        state = std::make_shared<QSet<QString>>();
    }

    void ConnectionLister::ForceUpdate()
    {
        mu.lock();
        update();
        mu.unlock();
    }


    void ConnectionLister::Loop()
    {
        while (true)
        {
            if (stop) return;
            QThread::msleep(1000);

            if (suspend || !Configs::dataStore->connection_statistics) continue;

            mu.lock();
            update();
            mu.unlock();
        }
    }

    void ConnectionLister::update()
    {
        bool ok;
        std::optional<libcore::ListConnectionsResp> resp = API::defaultClient->ListConnections(&ok);
        if (!ok)
        {
            return;
        }

        QMap<QString, ConnectionMetadata> toUpdate;
        QMap<QString, ConnectionMetadata> toAdd;
        QSet<QString> newState;
        QList<ConnectionMetadata> sorted;
        auto conns = resp->connections;
        for (auto conn : conns)
        {
            auto c = ConnectionMetadata();
            c.id = QString::fromUtf8(conn.id.c_str());
            c.createdAtMs = conn.created_at;
            c.dest = QString::fromUtf8(conn.dest.c_str());
            c.upload = conn.upload;
            c.download = conn.download;
            c.domain = QString::fromUtf8(conn.domain.c_str());
            c.network = QString::fromUtf8(conn.network.c_str());
            c.outbound = QString::fromUtf8(conn.outbound.c_str());
            c.process = QString::fromUtf8(conn.process.c_str());
            c.protocol = QString::fromUtf8(conn.protocol.c_str());
            if (sort == Default)
            {
                if (state->contains(c.id))
                {
                    toUpdate[c.id] = c;
                } else
                {
                    toAdd[c.id] = c;
                }
            } else
            {
                sorted.append(c);
            }
            newState.insert(c.id);
        }

        *state = std::move(newState);

        if (sort == Default)
        {
            runOnUiThread([=,this] {
                auto m = GetMainWindow();
                m->UpdateConnectionList(toUpdate, toAdd);
            });
        } else
        {
            const auto curSort = sort;
            const auto curAsc = asc;
            if (curSort == ByDownload)
            {
                std::sort(sorted.begin(), sorted.end(), [curAsc](const ConnectionMetadata& a, const ConnectionMetadata& b)
                {
                    if (a.download == b.download) return curAsc ? a.id > b.id : a.id < b.id;
                    return curAsc ? a.download < b.download : a.download > b.download;
                });
            }
            if (curSort == ByUpload)
            {
                std::sort(sorted.begin(), sorted.end(), [curAsc](const ConnectionMetadata& a, const ConnectionMetadata& b)
                {
                   if (a.upload == b.upload) return curAsc ? a.id > b.id : a.id < b.id;
                   return curAsc ? a.upload < b.upload : a.upload > b.upload;
                });
            }
            if (curSort == ByProcess)
            {
                std::sort(sorted.begin(), sorted.end(), [curAsc](const ConnectionMetadata& a, const ConnectionMetadata& b)
                {
                    if (a.process == b.process) return curAsc ? a.id > b.id : a.id < b.id;
                    return curAsc ? a.process > b.process : a.process < b.process;
                });
            }
            if (curSort == ByOutbound)
            {
                std::sort(sorted.begin(), sorted.end(), [curAsc](const ConnectionMetadata& a, const ConnectionMetadata& b)
                    {
                        if (a.outbound == b.outbound) return curAsc ? a.id > b.id : a.id < b.id;
                        return curAsc ? a.outbound > b.outbound : a.outbound < b.outbound;
                    });
            }
            if (curSort == ByProtocol)
            {
                std::sort(sorted.begin(), sorted.end(), [curAsc](const ConnectionMetadata& a, const ConnectionMetadata& b)
                    {
                        if (a.protocol == b.protocol) return curAsc ? a.id > b.id : a.id < b.id;
                        return curAsc ? a.protocol > b.protocol : a.protocol < b.protocol;
                    });
            }
            runOnUiThread([sorted] {
                auto m = GetMainWindow();
                if (m != nullptr) m->UpdateConnectionListWithRecreate(sorted);
            });
        }
    }

    void ConnectionLister::stopLoop()
    {
        stop = true;
    }

    void ConnectionLister::setSort(const ConnectionSort newSort)
    {
        QMutexLocker locker(&mu);
        if (newSort == ByTraffic)
        {
            if (sort == ByDownload && asc)
            {
                sort = ByUpload;
                asc = false;
                return;
            }
            if (sort == ByUpload && asc)
            {
                sort = ByDownload;
                asc = false;
                return;
            }
            if (sort == ByDownload)
            {
                asc = true;
                return;
            }
            if (sort == ByUpload)
            {
                asc = true;
                return;
            }
            sort = ByDownload;
            asc = false;
            return;
        }
        if (sort == newSort) asc = !asc;
        else
        {
            sort = newSort;
            asc = false;
        }
    }

}
