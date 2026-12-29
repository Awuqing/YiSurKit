package payment

import (
	"io"
	"net/http"
	"net/url"
)

// Acknowledge 仅在 Notify 查单与数据库提交成功后调用。原生渠道要求的响应各不相同。
func (s *Service) Acknowledge(w http.ResponseWriter, key string) {
	v := s.providers[key]
	if v == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body := "{}"
	contentType := "application/json; charset=utf-8"
	if v.Channel().Mode == "direct" {
		switch key {
		case "alipay":
			contentType, body = "text/plain; charset=utf-8", "success"
		case "wechat_pay":
			w.WriteHeader(http.StatusNoContent)
			return
		case "worldfirst":
			provider, ok := v.(*worldfirst)
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			u, _ := url.Parse(provider.notifyURL)
			body = `{"result":{"resultCode":"SUCCESS","resultStatus":"S","resultMessage":"success"}}`
			header, err := provider.headers(u.RequestURI(), "Response-Time", body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			for field, values := range header {
				w.Header()[field] = values
			}
		case "qq_wallet":
			contentType, body = "application/xml; charset=utf-8", "<xml><return_code>SUCCESS</return_code><return_msg>OK</return_msg></xml>"
		case "douyin_pay":
			body = `{"err_no":0,"err_tips":"success"}`
		}
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = io.WriteString(w, body)
}
