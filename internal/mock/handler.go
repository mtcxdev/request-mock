package mock

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type Engine struct{
	current atomic.Pointer[Config]
	logger *log.Logger
	jsonLog bool
}
func New(c Config,logger *log.Logger,jsonLog bool)*Engine{
	e:=&Engine{logger:logger,jsonLog:jsonLog};e.current.Store(&c);return e
}
// Call only with validated config. Bind address changes require restart.
func(e *Engine) Replace(c Config)error{
	old:=e.current.Load()
	if c.Server.Host!=old.Server.Host||c.Server.Port!=old.Server.Port{return errors.New("bind address changed; restart required")}
	e.current.Store(&c);return nil
}
func matchPath(pattern,path string)(map[string]string,bool){
	if !strings.HasPrefix(path,"/"){return nil,false}
	want,got:=splitPath(pattern),splitPath(path)
	if len(want)!=len(got){return nil,false}
	params:=map[string]string{}
	for i,s:=range want{
		if got[i]==""||strings.ContainsAny(got[i],"\x00\r\n\\"){return nil,false}
		if strings.HasPrefix(s,":"){params[s[1:]]=got[i]}else if s!=got[i]{return nil,false}
	}
	return params,true
}
func parseJSON(raw []byte)(map[string]any,bool){
	dec:=json.NewDecoder(bytes.NewReader(raw));dec.UseNumber()
	var value map[string]any
	if err:=dec.Decode(&value);err!=nil||value==nil{return nil,false}
	var extra any;if dec.Decode(&extra)!=io.EOF{return nil,false}
	return value,true
}
func equalJSON(a,b any)bool{
	x,err:=json.Marshal(a);if err!=nil{return false}
	y,err:=json.Marshal(b);return err==nil&&bytes.Equal(x,y)
}
func matches(m Match,r *http.Request,q url.Values,body map[string]any)bool{
	for k,v:=range m.Headers{
		values:=r.Header.Values(k)
		if len(values)!=1||values[0]!=v{return false}
	}
	for k,v:=range m.Query{
		values:=q[k];if len(values)!=1||values[0]!=v{return false}
	}
	for k,v:=range m.JSON{
		got,ok:=body[k];if !ok||!equalJSON(v,got){return false}
	}
	return true
}
var placeholder=regexp.MustCompile(`\{\{\s*(params|query)\.([A-Za-z_][A-Za-z0-9_-]{0,63})\s*\}\}`)
func substitute(value string,params map[string]string,q url.Values,limit int)(string,error){
	var out strings.Builder
	last:=0
	for _,index:=range placeholder.FindAllStringSubmatchIndex(value,-1){
		var replacement string
		kind:=value[index[2]:index[3]]
		name:=value[index[4]:index[5]]
		if kind=="params"{replacement=params[name]}else{replacement=q.Get(name)}
		if out.Len()+index[0]-last+len(replacement)>limit{return "",errors.New("response limit exceeded")}
		out.WriteString(value[last:index[0]])
		out.WriteString(replacement)
		last=index[1]
	}
	if out.Len()+len(value)-last>limit{return "",errors.New("response limit exceeded")}
	out.WriteString(value[last:])
	return out.String(),nil
}
func renderValue(value any,params map[string]string,q url.Values,budget *int)(any,error){
	switch v:=value.(type){
	case string:
		s,err:=substitute(v,params,q,*budget);if err!=nil{return nil,err};*budget-=len(s);return s,nil
	case []any:
		out:=make([]any,len(v));for i,item:=range v{child,err:=renderValue(item,params,q,budget);if err!=nil{return nil,err};out[i]=child};return out,nil
	case map[string]any:
		out:=make(map[string]any,len(v));for k,item:=range v{child,err:=renderValue(item,params,q,budget);if err!=nil{return nil,err};out[k]=child};return out,nil
	default:return value,nil
	}
}
func render(response Response,params map[string]string,q url.Values)([]byte,string,error){
	if response.Status==204||response.Status==205||response.Status==304{return nil,"",nil}
	if response.Text!=nil{
		v,err:=substitute(*response.Text,params,q,MaxResponse);if err!=nil{return nil,"",err}
		return []byte(v),"text/plain; charset=utf-8",nil
	}
	budget:=MaxResponse
	value,err:=renderValue(response.Body,params,q,&budget);if err!=nil{return nil,"",err}
	out,err:=json.Marshal(value);if err!=nil||len(out)>MaxResponse{return nil,"",errors.New("response invalid or too large")}
	return out,"application/json; charset=utf-8",nil
}
func cors(w http.ResponseWriter,r *http.Request,c Config)bool{
	origin:=r.Header.Get("Origin");if origin==""{return false}
	for _,allowed:=range c.Server.CORS{
		if allowed==origin||allowed=="*"{
			w.Header().Add("Vary","Origin");w.Header().Set("Access-Control-Allow-Origin",allowed)
			if r.Method=="OPTIONS"&&r.Header.Get("Access-Control-Request-Method")!=""{
				w.Header().Set("Access-Control-Allow-Methods","GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers","Content-Type, Authorization")
				w.WriteHeader(http.StatusNoContent);return true
			}
			return false
		}
	}
	return false
}
func(e *Engine) ServeHTTP(w http.ResponseWriter,r *http.Request){
	start:=time.Now();status:=http.StatusInternalServerError
	defer func(){
		if e.logger==nil{return}
		// Never log query strings, request bodies, headers or dynamic path values.
		entry:=map[string]any{"method":r.Method,"status":status,"duration_ms":time.Since(start).Milliseconds()}
		if e.jsonLog{data,_:=json.Marshal(entry);e.logger.Print(string(data))}else{e.logger.Printf("%q %d %s",r.Method,status,time.Since(start).Round(time.Millisecond))}
	}()
	c:=e.current.Load()
	if cors(w,r,*c){status=http.StatusNoContent;return}
	replyError:=func(code int,message string){
		status=code;w.Header().Set("Content-Type","application/json; charset=utf-8");w.WriteHeader(code)
		if r.Method!="HEAD"{_ = json.NewEncoder(w).Encode(map[string]string{"error":message})}
	}
	if len(r.URL.EscapedPath())>4096||len(r.URL.RawQuery)>8192{replyError(414,"request target too large");return}
	if strings.Contains(strings.ToLower(r.URL.EscapedPath()),"%2f"){replyError(400,"encoded path separator unsupported");return}
	q,err:=url.ParseQuery(r.URL.RawQuery);if err!=nil{replyError(400,"invalid query");return}
	r.Body=http.MaxBytesReader(w,r.Body,MaxBody)
	raw,err:=io.ReadAll(r.Body);_ = r.Body.Close()
	if err!=nil{
		var tooLarge *http.MaxBytesError;if errors.As(err,&tooLarge){replyError(413,"request body too large")}else{replyError(400,"cannot read body")};return
	}
	body,ok:=parseJSON(raw);if !ok{body=nil}
	pathFound,methodFound:=false,false
	for _,route:=range c.Routes{
		params,match:=matchPath(route.Path,r.URL.Path);if !match{continue};pathFound=true
		if route.Method!=r.Method{continue};methodFound=true
		if !matches(route.Match,r,q,body){continue}
		data,contentType,err:=render(route.Response,params,q)
		if err!=nil{replyError(500,"response generation failed");return}
		if route.Response.Delay!=""{
			delay,_:=time.ParseDuration(route.Response.Delay)
			timer:=time.NewTimer(delay);defer timer.Stop()
			select{case <-r.Context().Done():status=499;return;case <-timer.C:}
		}
		if contentType!=""{w.Header().Set("Content-Type",contentType)}
		for k,v:=range route.Response.Headers{w.Header().Set(k,v)}
		status=route.Response.Status;w.WriteHeader(status)
		if r.Method!="HEAD"&&status!=204&&status!=205&&status!=304{_,_=w.Write(data)}
		return
	}
	if pathFound&&!methodFound{replyError(405,"method not configured");return}
	replyError(404,"no matching route")
}
