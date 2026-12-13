package mock

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const MaxConfig = 1 << 20
const MaxBody = 1 << 20
const MaxResponse = 2 << 20

type Config struct {
	Server ServerConfig `json:"server" yaml:"server"`
	Routes []Route `json:"routes" yaml:"routes"`
}
type ServerConfig struct {
	Host string `json:"host" yaml:"host"`
	Port int `json:"port" yaml:"port"`
	CORS []string `json:"cors" yaml:"cors"`
}
type Route struct {
	Method string `json:"method" yaml:"method"`
	Path string `json:"path" yaml:"path"`
	Match Match `json:"match" yaml:"match"`
	Response Response `json:"response" yaml:"response"`
}
type Match struct {
	Headers map[string]string `json:"headers" yaml:"headers"`
	Query map[string]string `json:"query" yaml:"query"`
	JSON map[string]any `json:"json" yaml:"json"`
}
type Response struct {
	Status int `json:"status" yaml:"status"`
	Delay string `json:"delay" yaml:"delay"`
	Headers map[string]string `json:"headers" yaml:"headers"`
	Body any `json:"body" yaml:"body"`
	Text *string `json:"text" yaml:"text"`
}

var methods = map[string]bool{"GET":true,"POST":true,"PUT":true,"PATCH":true,"DELETE":true,"HEAD":true,"OPTIONS":true}
var paramName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")
var headerName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
var blockedHeader = map[string]bool{"Content-Length":true,"Transfer-Encoding":true,"Connection":true,"Upgrade":true,"Trailer":true,"Keep-Alive":true,"Proxy-Connection":true,"Te":true}

func validHeader(name,value string, response bool) bool {
	if len(name)>128 || !headerName.MatchString(name) || len(value)>8192 {return false}
	for _,r:=range value {if r<32&&r!='	'||r==127{return false}}
	return !response||(!blockedHeader[http.CanonicalHeaderKey(name)]&&!strings.HasPrefix(strings.ToLower(name),"access-control-"))
}
func validateHeaders(headers map[string]string,response bool) error {
	seen:=map[string]bool{}
	for k,v:=range headers{
		lower:=strings.ToLower(k)
		if seen[lower]||!validHeader(k,v,response){return errors.New("invalid or duplicate header")}
		seen[lower]=true
	}
	return nil
}
func splitPath(path string) []string {
	if path=="/"{return nil}
	return strings.Split(strings.TrimPrefix(path,"/"),"/")
}
func validPath(path string) bool {
	if path==""||len(path)>1024||path[0]!='/'||strings.ContainsAny(path,"?#\\%")||strings.Contains(path,"//")||(len(path)>1&&strings.HasSuffix(path,"/")){return false}
	seen:=map[string]bool{}
	for _,s:=range splitPath(path){
		if s=="."||s==".."||s==""{return false}
		if strings.HasPrefix(s,":"){
			p:=s[1:];if !paramName.MatchString(p)||seen[p]{return false};seen[p]=true
		}else if strings.Contains(s,":"){return false}
		for _,r:=range s{if r<33||r==127{return false}}
	}
	return true
}

// Reject YAML aliases, complex keys and duplicate mapping keys before decoding.
// The limits apply to both YAML and JSON input.
func validateNode(n *yaml.Node,depth int,count *int) error{
	(*count)++
	if depth>48||*count>20000{return errors.New("configuration complexity limit exceeded")}
	if n.Kind==yaml.AliasNode||n.Anchor!=""{return errors.New("YAML anchors and aliases are unsupported")}
	if n.Kind==yaml.MappingNode{
		seen:=map[string]bool{}
		for i:=0;i<len(n.Content);i+=2{
			key:=n.Content[i]
			if key.Kind!=yaml.ScalarNode||key.Tag!="!!str"||seen[key.Value]{return errors.New("mapping keys must be unique strings")}
			seen[key.Value]=true
		}
	}
	for _,child:=range n.Content{if err:=validateNode(child,depth+1,count);err!=nil{return err}}
	return nil
}
func Load(path string)(Config,error){
	f,err:=os.Open(path);if err!=nil{return Config{},err};defer f.Close()
	info,err:=f.Stat();if err!=nil{return Config{},err}
	if !info.Mode().IsRegular(){return Config{},errors.New("configuration must be a regular file")}
	data,err:=io.ReadAll(io.LimitReader(f,MaxConfig+1));if err!=nil{return Config{},err}
	return Parse(data,strings.EqualFold(filepath.Ext(path),".json"))
}
func Parse(data []byte,asJSON bool)(Config,error){
	var c Config
	if len(data)>MaxConfig{return c,errors.New("configuration too large")}
	var node yaml.Node
	d:=yaml.NewDecoder(bytes.NewReader(data))
	if err:=d.Decode(&node);err!=nil{return c,errors.New("invalid configuration syntax")}
	var extra yaml.Node
	if d.Decode(&extra)!=io.EOF{return c,errors.New("expected one configuration document")}
	count:=0
	if err:=validateNode(&node,0,&count);err!=nil{return c,err}
	if asJSON{
		j:=json.NewDecoder(bytes.NewReader(data));j.DisallowUnknownFields();j.UseNumber()
		if err:=j.Decode(&c);err!=nil{return c,errors.New("invalid JSON configuration or unknown field")}
		var more any;if j.Decode(&more)!=io.EOF{return c,errors.New("expected one JSON document")}
	}else{
		y:=yaml.NewDecoder(bytes.NewReader(data));y.KnownFields(true)
		if err:=y.Decode(&c);err!=nil{return c,errors.New("invalid YAML configuration or unknown field")}
	}
	if err:=c.Validate();err!=nil{return Config{},err};return c,nil
}
func(c *Config) Validate()error{
	if c.Server.Host==""{c.Server.Host="127.0.0.1"}
	if c.Server.Host!="localhost"&&net.ParseIP(c.Server.Host)==nil{return errors.New("host must be localhost or an IP address")}
	if c.Server.Port==0{c.Server.Port=8080}
	if c.Server.Port<1||c.Server.Port>65535{return errors.New("invalid port")}
	if len(c.Server.CORS)>32{return errors.New("too many CORS origins")}
	for _,origin:=range c.Server.CORS{
		if origin=="*"{continue}
		if !regexp.MustCompile("^https?://[A-Za-z0-9.\\[\\]:-]+$").MatchString(origin){return errors.New("CORS origins must be exact HTTP(S) origins or *")}
	}
	if len(c.Routes)==0||len(c.Routes)>256{return errors.New("configure 1–256 routes")}
	for i:=range c.Routes{
		r:=&c.Routes[i];r.Method=strings.ToUpper(r.Method)
		if !methods[r.Method]||!validPath(r.Path){return fmt.Errorf("route %d: invalid method or path",i+1)}
		if r.Response.Status==0{r.Response.Status=200}
		if r.Response.Status<200||r.Response.Status>599{return fmt.Errorf("route %d: invalid status",i+1)}
		if r.Response.Delay!=""{
			d,err:=time.ParseDuration(r.Response.Delay);if err!=nil||d<0||d>10*time.Second{return fmt.Errorf("route %d: delay must be 0–10s",i+1)}
		}
		if r.Response.Text!=nil&&r.Response.Body!=nil{return fmt.Errorf("route %d: use body or text, not both",i+1)}
		if err:=validateHeaders(r.Match.Headers,false);err!=nil{return fmt.Errorf("route %d: invalid match headers",i+1)}
		if err:=validateHeaders(r.Response.Headers,true);err!=nil{return fmt.Errorf("route %d: invalid response headers",i+1)}
		for k,v:=range r.Match.Query{if k==""||len(k)>128||len(v)>8192{return fmt.Errorf("route %d: invalid query condition",i+1)}}
		if _,err:=json.Marshal(r.Match.JSON);err!=nil{return fmt.Errorf("route %d: JSON conditions must be JSON-compatible",i+1)}
		data,err:=json.Marshal(r.Response.Body);if err!=nil||len(data)>MaxResponse{return fmt.Errorf("route %d: invalid or oversized response body",i+1)}
		if r.Response.Text!=nil&&len(*r.Response.Text)>MaxResponse{return fmt.Errorf("route %d: response too large",i+1)}
	}
	return nil
}

func(c Config) Loopback()bool{
	if c.Server.Host=="localhost"{return true}
	ip:=net.ParseIP(c.Server.Host);return ip!=nil&&ip.IsLoopback()
}
