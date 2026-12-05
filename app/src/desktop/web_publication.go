package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"rsc.io/qr"
	"telegramarchivekit/desktop/webpublish"
	"telegramarchivekit/internal/platform"
)

const restoreWebPublicationArg = "--restore-web-publication"

func (b *Bridge) publicationRPC(method string, raw json.RawMessage) (any, error) {
	if b.publication == nil {
		return nil, errors.New("网页部署尚未初始化")
	}
	switch method {
	case "webPublishStatus":
		return b.publication.Status(true), nil
	case "webPublishSave", "webPublishStart":
		var config webpublish.Config
		if err := json.Unmarshal(raw, &config); err != nil {
			return nil, errors.New("网页部署设置无效")
		}
		if config.KeepOnExit || config.Auto {
			root := b.facade.PublicationRoot()
			drive := strings.TrimSuffix(strings.ToUpper(filepath.VolumeName(root)), ":")
			b.mountMu.Lock()
			mount := b.mounts[drive]
			b.mountMu.Unlock()
			if mount != nil {
				if mount.endpoint.Kind != "ssh" {
					return nil, errors.New("此档案库使用客户端的临时挂载。请改用 SSH 持久挂载、UNC 路径或 Windows 管理的网络驱动器，再启用退出后部署或登录自动部署")
				}
				if config.Auto && !b.canAutoMountSSHOnLogin(root, mount.endpoint) {
					return nil, errors.New("当前 SSH 挂载需要登录密码且尚未保存。请先在「远程连接」中保存连接与密码（或改用 SSH 密钥/别名），再启用登录 Windows 后自动部署")
				}
			}
		}
		if err := b.publication.Save(config, method == "webPublishStart"); err != nil {
			return nil, err
		}
		return b.publication.Status(false), nil
	case "webPublishStop":
		if err := b.publication.Stop(); err != nil {
			return nil, err
		}
		return b.publication.Status(false), nil
	case "webPublishOpen", "webPublishQR":
		var p struct{ URL string }
		if json.Unmarshal(raw, &p) != nil || !b.publication.HasAddress(p.URL) {
			return nil, errors.New("该部署地址已不可用")
		}
		if method == "webPublishOpen" {
			return nil, platform.Open(p.URL)
		}
		code, err := qr.Encode(p.URL, qr.M)
		if err != nil {
			return nil, err
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()), nil
	case "webPublishCheckPort", "webPublishEndPortOwner":
		var p struct {
			Port    int
			PID     uint32
			Started string
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, errors.New("端口检查参数无效")
		}
		if method == "webPublishEndPortOwner" {
			if err := webpublish.EndPortOwner(p.Port, p.PID, p.Started); err != nil {
				return nil, err
			}
			b.publication.Refresh()
			return nil, nil
		}
		return webpublish.CheckPort(p.Port)
	default:
		return nil, errors.New("不支持的网页部署操作")
	}
}

func (b *Bridge) showWebPublication() {
	b.showWindow()
	if b.window != nil {
		b.window.ExecJS(`window.dispatchEvent(new Event('tak:show-web-publication'))`)
	}
}
