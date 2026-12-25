



#include <nekobox/stats/traffic/TrafficLooper.hpp>
#include <nekobox/api/RPC.h>
#include <nekobox/global/GuiUtils.hpp>
#include <nekobox/ui/mainwindow_interface.h>

#include <QElapsedTimer>
#include <QJsonDocument>
#include <QThread>

namespace Stats {

TrafficLooper *trafficLooper = new TrafficLooper;
QElapsedTimer elapsedTimer;

#define MIGRATE_LOG(proxy, uplink) \
                Stats::databaseLogger->total_##proxy->uplink += proxy->uplink; \
                proxy->uplink = 0;

        TrafficLooper::TrafficLooper(){
            this->save_control_no_save(true);
            proxy = std::make_shared<Stats::TrafficData>("proxy");
            direct = std::make_shared<Stats::TrafficData>("direct");
        }

        void TrafficLooper::initialize(){
            if (this->save_control_no_save()){
                this->Load();
                this->save_control_no_save(false);
                MIGRATE_LOG(proxy, uplink)
                MIGRATE_LOG(proxy, downlink)
                MIGRATE_LOG(direct, uplink)
                MIGRATE_LOG(direct, downlink)
            }
        }

  
qint64 TrafficLooper::total_direct_download(){
    return direct->downlink;
}


qint64 TrafficLooper::total_proxy_download(){
    return proxy->downlink;
}


qint64 TrafficLooper::total_direct_upload(){
    return direct->uplink;
}

qint64 TrafficLooper::total_proxy_upload(){
    return proxy->uplink;
}

void TrafficLooper::UpdateAll() {
  if (Configs::dataStore->disable_traffic_stats) {
    return;
  }

  auto resp = API::defaultClient->QueryStats();
  proxy->uplink_rate = 0;
  proxy->downlink_rate = 0;
  direct->uplink_rate = 0;
  direct->downlink_rate = 0;

  int proxyUp = 0, proxyDown = 0;
  if (resp.has_value()) {
    auto & ups = resp->ups;
    auto & downs = resp->downs;

    for (const auto &item : this->items) {
      auto tag = (item->tag);
      if (!ups.contains(tag))
        continue;
      auto now = elapsedTimer.elapsed();
      auto interval = now - item->last_update;
      item->last_update = now;
      if (interval <= 0)
        continue;
      auto up = ups[tag];
      auto down = downs[tag];
      if (item->tag == "proxy") {
        proxyUp = up;
        proxyDown = down;
      }
      item->uplink += up;
      item->downlink += down;
      item->uplink_rate =
          static_cast<double>(up) * 1000.0 / static_cast<double>(interval);
      item->downlink_rate =
          static_cast<double>(down) * 1000.0 / static_cast<double>(interval);
      if (item->ignoreForRate)
        continue;

      TrafficData * data_edit = (item->tag == "direct") ? direct.get() : proxy.get();

        data_edit->uplink += up;
        data_edit->downlink += down;
        data_edit->uplink_rate += item->uplink_rate;
        data_edit->downlink_rate += item->downlink_rate;
    }
  }
  if (isChain) {
    for (const auto &item : this->items) {
      if (item->isChainTail) {
        item->uplink += proxyUp;
        item->downlink += proxyDown;
      }
    }
  }
}

void TrafficLooper::Loop() {
  elapsedTimer.start();
  while (true) {
    QThread::msleep(1000); // refresh every one second

    if (Configs::dataStore->disable_traffic_stats) {
      continue;
    }

    // profile start and stop
    if (!loop_enabled) {
      // 停止
      if (looping) {
        looping = false;
        runOnUiThread([=, this] {
          auto m = GetMainWindow();
          m->refresh_status("STOP");
          m->update_traffic_graph(0, 0, 0, 0);
        });
      }
      continue;
    } else {
      // 开始
      if (!looping) {
        looping = true;
      }
    }

    loop_mutex.lock();

    UpdateAll();

    bool hasProxy = (proxy != nullptr && direct != nullptr);
    QString statusText;
    long long proxyDown = 0, proxyUp = 0, directDown = 0, directUp = 0;
    if (hasProxy) {
      statusText = QObject::tr("Proxy: ⚡%1 📦%3\nDirect: ⚡%2 📦%4")
                       .arg(proxy->DisplaySpeed(), direct->DisplaySpeed(),
                            proxy->DisplayTraffic(), direct->DisplayTraffic());
      proxyDown = proxy->downlink_rate;
      proxyUp = proxy->uplink_rate;
      directDown = direct->downlink_rate;
      directUp = direct->uplink_rate;
    }
    QList<int> itemIds;
    for (const auto &item : items) {
      if (item != nullptr && item->id >= 0) {
        itemIds.append(item->id);
      }
    }

    loop_mutex.unlock();

    runOnUiThread([hasProxy, statusText, proxyDown, proxyUp, directDown, directUp, itemIds] {
      auto m = GetMainWindow();
      if (m == nullptr) return;
      if (hasProxy) {
        m->refresh_status(statusText);
        m->update_traffic_graph(proxyDown, proxyUp, directDown, directUp);
      }
      for (int id : itemIds) {
        m->refresh_proxy_list(id);
      }
    });
  }
}

} // namespace Stats
